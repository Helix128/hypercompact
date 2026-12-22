# Architecture

Hypercompact has two entry points that share the same compaction and session rules:

- Hooks: the client calls `hypercomp` whenever it emits a lifecycle event.
- Relay: for Codex API-key sessions, `hypercomp proxy` compacts eligible output inside the outgoing Responses API request.

The filesystem, agent protocols and HTTP relay live in adapters at the edge, so the core does no I/O. [Client setup](README.md#install-and-launch)

---

## Package layout

| Layer | Package | Role |
| --- | --- | --- |
| Domain | [`internal/domain/compact`](internal/domain/compact/fold.go) | Folds recognized output into deterministic, reversible views; provides versioned `codec/v1/*` codecs, [`invariants.go`](internal/domain/compact/invariants.go), [`cost_policy.go`](internal/domain/compact/cost_policy.go), and [`replay.go`](internal/domain/compact/replay.go) |
| | [`internal/domain/evidence`](internal/domain/evidence/index.go) | Searches verified originals and builds bounded line-range views |
| | [`internal/domain/policy`](internal/domain/policy/command.go) | Decides which commands may be compacted or wrapped |
| | [`internal/domain/session`](internal/domain/session/state.go) | Session identity, state, projection decisions, history and statistics (including `LocalStoreReads`, `LocalStoreHits`, `LocalStoreBytesScanned`) |
| | [`internal/domain/skills`](internal/domain/skills) | Skill definitions served to agents |
| | [`internal/domain/trajectory`](internal/domain/trajectory/pressure.go) | Capacity pressure planning, anchored `Checkpoint` manifests (`PlanPressureAndCheckpoint`), and `ProviderPrefixMetrics` vs `LocalStoreMetrics` separation |
| Application | [`internal/application/hooks`](internal/application/hooks/hooks.go) | Command wrapping, output projection, events, recovery lookup and statistics |
| | [`internal/application/proxy`](internal/application/proxy/coordinator.go) | Request and response handling through its codec and store interfaces |
| | [`internal/application/update`](internal/application/update/update.go) | Resolves the requested release, verifies the SHA-256 and validates the bundle before handing it to the installer |
| Adapters | [`internal/adapters/storage/fs`](internal/adapters/storage/fs/store.go) | Persists session data and implements session storage |
| | [`storage/skillsfs`](internal/adapters/storage/skillsfs) | Loads the embedded skills ([`skills/embed.go`](skills/embed.go)) |
| | [`protocol/claude`](internal/adapters/protocol/claude/hooks.go), [`codex`](internal/adapters/protocol/codex/hooks.go), [`agy`](internal/adapters/protocol/agy/hooks.go) | Parse each hook format and shape its response |
| | [`protocol/responses`](internal/adapters/protocol/responses/codec.go) | Inspects and patches Responses API JSON |
| | [`protocol/mcp`](internal/adapters/protocol/mcp) | MCP server exposing the `hypercompact-skills` tools and `artifact_evidence` |
| | [`protocol/strictjson`](internal/adapters/protocol/strictjson) | Strict JSON support |
| | [`hookenv`](internal/adapters/hookenv/hooks.go) | Opens and locates hook sessions |
| | [`runner`](internal/adapters/runner/exec.go) | Executes wrapped commands |
| | [`installer`](internal/adapters/installer/install.go) | Installs hook configuration |
| | [`release`](internal/adapters/release) | Reads release metadata and assets from GitHub and replaces installed binaries |
| | [`httpproxy`](internal/adapters/httpproxy/relay.go) | Local HTTP and upstream transport |
| | [`cli/maincli`](internal/adapters/cli/maincli), [`cli/hookscli`](internal/adapters/cli/hookscli/cli.go), [`cli/proxycli`](internal/adapters/cli/proxycli/cli.go), [`cli/evidencecli`](internal/adapters/cli/evidencecli), [`cli/cliargs`](internal/adapters/cli/cliargs) | Top-level dispatcher, hook, proxy and evidence commands, shared argument parsing |
| Entry points | [`cmd/hypercomp`](cmd/hypercomp/main.go) | Composition root of the single `hypercomp` binary |

All adapter paths above are under `internal/adapters/`.

---

## Dependency direction

```mermaid
flowchart TD
    cmd["cmd/* composition roots"] --> cli["adapters/cli"]
    cli --> protocol["adapters/protocol"]
    cli --> runner["adapters/runner"]
    cli --> installer["adapters/installer"]
    cli --> http["adapters/httpproxy"]
    cli --> hookenv["adapters/hookenv"]
    protocol --> hookenv["adapters/hookenv"]
    protocol --> apphooks["application/hooks"]
    runner --> apphooks
    runner --> hookenv
    runner --> policy["domain/policy"]
    installer --> policy
    http --> appproxy["application/proxy"]
    hookenv --> fs["adapters/storage/fs"]
    hookenv --> apphooks
    cli --> fs
    apphooks --> policy
    apphooks --> session["domain/session"]
    appproxy --> session
    session --> compact["domain/compact"]
    fs --> session
    http --> responses["protocol/responses codec"]
    responses --> appproxy
    cli --> apphooks
```

Domain packages import only other domain packages. Application packages import from the domain and application layers. An import test enforces both rules and rejects direct imports of `os`, `os/exec`, `syscall` and `net/http` in those layers. Adapters implement the ports that application use cases consume. [Import test](internal/arch_test.go)

---

## Hook surfaces and recovery details

| Client | Events handled |
| --- | --- |
| Claude Code | `SessionStart`, `PreToolUse` (`Bash`), `PostToolUse`, `PostToolUseFailure`, `PreCompact`, `PostCompact` |
| Codex CLI | `SessionStart`, `SubagentStart`, `PreToolUse`, `PreCompact`, `PostCompact` |
| Antigravity | `SessionStart`, `PreToolUse` (`run_command`), `PostInvocation` (activity badge) |
| OpenCode | tool `execute.after`, session `context`, session `compaction` |

- Claude Code `PostToolUse` leaves a passing test suite literal when the command wrote to a separate stderr.
- Hook sessions mint 12-hex recovery IDs. A lookup accepts any unique prefix of at least 8 hex digits, and older 32-hex IDs still verify.
- `search --related` ranks original lines by distinct query terms and gives rarer terms more weight.
- A relative `--evidence-workspace` resolves against the MCP server's working directory. `artifact_evidence` reads the hook store; relay artifacts are read through `hypercomp proxy`.

---

## Claude Code PostToolUse

The diagram follows a successful Bash result. Other recognized tools take the same projection path once their protocol-specific output has been extracted.

```mermaid
sequenceDiagram
    participant Claude as Claude Code
    participant Adapter as Claude protocol adapter
    participant Policy as domain/policy
    participant Hooks as application/hooks
    participant Store as filesystem session store
    Claude->>Adapter: PostToolUse event and tool output
    Adapter->>Policy: CanCompactBashCommand(command)
    Policy-->>Adapter: eligible
    Adapter->>Hooks: Project(session, call ID, output)
    Hooks->>Store: ProjectKind or ProjectAuto
    Store-->>Hooks: reversible compacted view
    Hooks-->>Adapter: view
    Adapter-->>Claude: updatedToolOutput
```

---

## Codex or AGY PreToolUse wrapper

Codex and AGY use different JSON shapes and response fields. Each adapter checks the event, then both share the same policy and command runner format. The `agy` path identifies its session from the event working directory.

```mermaid
sequenceDiagram
    participant Agent as Codex CLI or AGY
    participant Adapter as agent protocol adapter
    participant Hooks as application/hooks
    participant Policy as domain/policy
    participant Runner as hypercomp exec
    participant Store as filesystem session store
    Agent->>Adapter: PreToolUse command event
    Adapter->>Hooks: PlanCommand(command, session, call ID)
    Hooks->>Policy: Check eligibility and build wrapper
    Policy-->>Hooks: wrapping plan
    Hooks-->>Adapter: wrapped command or ineligible result
    alt command is eligible
        Adapter-->>Agent: updated command input
        Agent->>Runner: execute wrapped command
        Runner->>Runner: run command and capture output
        Runner->>Hooks: project eligible output
        Hooks->>Store: persist projection decision
        Store-->>Hooks: view
        Hooks-->>Runner: output to present
        Runner-->>Agent: compacted or original output
    else command is ineligible
        Adapter-->>Agent: neutral response
    end
```

---

## hypercomp proxy relay

The local relay authenticates the client, asks the application coordinator to validate and prepare the request JSON, forwards it upstream, then records the completed response. In compact mode, losing the transformed state produces a conflict response.

```mermaid
sequenceDiagram
    participant Codex as Codex CLI
    participant Relay as adapters/httpproxy
    participant App as application/proxy coordinator
    participant Codec as Responses protocol codec
    participant Store as filesystem session store
    participant API as Responses API
    Codex->>Relay: POST /v1/responses with local bearer token
    Relay->>Relay: validate host, token, route, and body size
    Relay->>App: PrepareOutbound(request)
    App->>Store: verify state and load projections/history
    Store-->>App: stored session information
    App->>Codec: inspect and prepare request
    Codec-->>App: outbound request bytes
    alt invalid request or inconsistent session
        App-->>Relay: bad request or conflict
        Relay-->>Codex: JSON error response
    else accepted request
        App-->>Relay: prepared request
        Relay->>API: forward with upstream API key
        API-->>Relay: response stream
        Relay-->>Codex: forward response stream
        Relay->>App: RecordResponse(response)
        App->>Store: record calls, boundaries, and statistics
    end
```

Both CLIs share one evidence adapter for artifact facts, search and neighborhoods. Each CLI resolves the original through its own existing recovery store.

The filesystem store keeps the session JSON format stable. Recovery checks saved views against the original output, and relay replay preserves every byte outside the projected fields.

When `--router` (or `HC_ROUTER=1`) is enabled, both `hypercomp` opt into `CostPolicy` selection over `codec/v1/*` candidates with `VerifyProtectedInvariants`. They also coordinate through `PlanPressureAndCheckpoint` (`PreCompact`/`PostCompact` anchored `Checkpoint` manifests) and report `ProviderPrefixMetrics` and `LocalStoreMetrics` separately (`PressureTelemetry()`). Unknown future codec versions fail closed on replay. [Session model](internal/domain/session/state.go) · [Responses codec](internal/adapters/protocol/responses/request.go) · [Pressure & checkpoint](internal/domain/trajectory/pressure.go)
