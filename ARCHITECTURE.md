# Architecture

Installed hooks call `hc-hooks` when the client emits a lifecycle event. For Codex API-key sessions, `hc-proxy` can instead compact eligible output in the outgoing Responses API request. Both paths use the same compaction and session rules. The filesystem, agent protocols, and HTTP relay sit in adapters at the edge. [Client setup](README.md#install-and-launch)

## Package layout

- [`internal/domain/compact`](internal/domain/compact/fold.go) folds recognized output into deterministic, reversible views.
- [`internal/domain/policy`](internal/domain/policy/command.go) decides which commands may be compacted or wrapped.
- [`internal/domain/session`](internal/domain/session/state.go) defines session identity, state, projection decisions, history, and statistics.
- [`internal/application/hooks`](internal/application/hooks/hooks.go) coordinates command wrapping, output projection, events, recovery lookup, and statistics.
- [`internal/application/proxy`](internal/application/proxy/coordinator.go) coordinates request and response handling through its codec and store interfaces.
- [`internal/adapters/storage/fs`](internal/adapters/storage/fs/store.go) persists session data and implements session storage.
- [`internal/adapters/protocol/claude`](internal/adapters/protocol/claude/hooks.go), [`codex`](internal/adapters/protocol/codex/hooks.go), and [`agy`](internal/adapters/protocol/agy/hooks.go) parse each hook format and shape its response. [`internal/adapters/protocol/responses`](internal/adapters/protocol/responses/codec.go) inspects and patches Responses API JSON. `internal/adapters/protocol/strictjson` provides strict JSON support.
- [`internal/adapters/hookenv`](internal/adapters/hookenv/hooks.go) opens and locates hook sessions. [`internal/adapters/runner`](internal/adapters/runner/exec.go) executes wrapped commands. [`internal/adapters/installer`](internal/adapters/installer/install.go) installs hook configuration.
- [`internal/adapters/httpproxy`](internal/adapters/httpproxy/relay.go) handles local HTTP and upstream transport. [`internal/adapters/cli/hookscli`](internal/adapters/cli/hookscli/cli.go) and [`proxycli`](internal/adapters/cli/proxycli/cli.go) provide the command line interfaces.
- [`cmd/hc-hooks`](cmd/hc-hooks/main.go) and [`cmd/hc-proxy`](cmd/hc-proxy/main.go) are composition roots.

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

Within the project, domain packages import other domain packages, and application packages import from the domain and application layers. The import test enforces those rules and rejects direct imports of `os`, `os/exec`, `syscall`, and `net/http` in both layers. Adapters implement the ports that application use cases consume. [Import test](internal/arch_test.go)

## Claude Code PostToolUse

The diagram shows a successful Bash tool result. Other recognized tools follow the same projection path after their protocol-specific output is extracted.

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

## Codex or AGY PreToolUse wrapper

Codex and AGY expose different JSON shapes and response fields. Each adapter checks the event, then both use the shared policy and command runner format. The `agy` path uses the event working directory when identifying its session.

```mermaid
sequenceDiagram
    participant Agent as Codex CLI or AGY
    participant Adapter as agent protocol adapter
    participant Hooks as application/hooks
    participant Policy as domain/policy
    participant Runner as hc-hooks exec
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

## hc-proxy relay

The local relay authenticates the client, asks the application coordinator to validate and prepare request JSON, forwards it upstream, then records a completed response. In compact mode, lost transformed state produces a conflict response.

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

The filesystem store preserves the session JSON format. Recovery verifies saved views against the original output, and relay replay preserves bytes outside the projected fields. [Session model](internal/domain/session/state.go) · [Responses codec](internal/adapters/protocol/responses/request.go)
