# Hooks and plugins

`hypercomp hooks` runs `hc-hooks`, the CLI that installs and manages Hypercompact's integrations. Your client loads the hook or plugin from its own configuration when a session starts.

---

## Install the hooks

After building Hypercompact, run the install command for the client you use.

```sh
hypercomp hooks install codex
hypercomp hooks status
```

That registers the Codex hooks for your user account, and `codex` works as usual afterwards. Use `claude` or `agy` as the target for those clients.

| Flag | Effect |
| --- | --- |
| `--scope project` | Install in the current checkout |
| `--dir PATH` | Install in a different checkout |
| `--mode observe` | Record eligible output without changing it (the default mode is `compact`) |

[Build and install](../../README.md#install-and-launch)

---

## Supported hook surfaces

| Agent | Hook events and mechanisms | Config location (`--scope user` / `--scope project`) | Notes |
| --- | --- | --- | --- |
| **Claude Code** (`claude`) | `SessionStart` (`additionalContext`), `PreToolUse` (`updatedInput.command`) for `Bash`, `PostToolUse` (`updatedToolOutput` for `Bash`, `Grep`, `Glob`, `WebFetch`, `WebSearch`, `mcp__*`), `PostToolUseFailure`, `PreCompact`, `PostCompact` (`additionalContext`) | `~/.claude/settings.json` / `.claude/settings.json` | Replaces tool output after completion. Re-injects recoverable `hc-hooks show` IDs after `/compact`. |
| **Codex CLI** (`codex`) | `SessionStart`, `SubagentStart` (`additionalContext`), `PreToolUse` (`updatedInput.command`), `PreCompact`, `PostCompact` | `~/.codex/hooks.json` / `.codex/hooks.json` | Wraps eligible shell commands with `hc-hooks exec`. Prints the original output when the sandbox blocks its state writes. |
| **Antigravity** (`agy`) | `SessionStart` (`injectSteps`), `PreToolUse` (`overwrite.CommandLine` with `"decision": "ask"`), `PostInvocation` (zero-token `user_markdown` badge) | `~/.gemini/config/plugins/hypercompact/` / `.agents/plugins/hypercompact/` | Ships `plugin.json` and `hooks.json`. Keeps user permission prompts and sandbox rules. |

---

## Commands

| Command | Purpose |
| --- | --- |
| `hypercomp hooks install <claude\|codex\|agy\|all> [--scope user\|project] [--dir PATH] [--mode observe\|compact]` | Installs Hypercompact's hooks without touching your existing hooks and settings |
| `hypercomp hooks uninstall <claude\|codex\|agy\|all> [--scope user\|project] [--dir PATH]` | Removes only Hypercompact's hook entries or AGY plugin directory |
| `hypercomp hooks status [--scope user\|project] [--dir PATH] [--json]` | Shows installed CLIs, hook surfaces, config paths and the active mode |
| `hypercomp hooks doctor [--json]` | Checks that `claude`, `codex` and `agy` are available and reports the state directory |
| `hypercomp hooks show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude\|codex\|agy]` | Recovers the exact original output, or an inclusive 1-based line range, from workspace-scoped session state |
| `hc-hooks facts <REF_ID>` | Reports byte and line counts and heuristic evidence counts without returning source text |
| `hc-hooks search <REF_ID> [--regex] [--kind diagnostics\|paths\|symbols] [--] [QUERY]` | Finds exact original lines by literal or RE2 query. Use a kind alone to browse candidate evidence. |
| `hc-hooks around <REF_ID> [--context N] [search options] [--] [QUERY]` | Returns the matching lines with their original neighborhoods. Defaults to two lines on either side. |
| `hypercomp hooks stats [--session ID] [--agent claude\|codex\|agy]` | Prints local counters: eligible events, changed events, bytes before and after, native compactions |
| `hypercomp hooks sessions [--agent claude\|codex\|agy] [--json]` | Lists active workspace sessions |

The evidence commands accept the same `--session` and `--agent` selectors as `show`.
Searches are case-sensitive by default. Use `--` before a query starting with a dash.
Results are JSON with 1-based line ranges. For another page, pass the returned
`next_after` as `--after`. The default page has up to 10 matches. A page
includes up to 8 KiB of source text. When a single range exceeds that cap,
the response gives its bounds and omitted byte count. Use `show --lines FIRST:LAST`
to read the exact range in smaller pieces. Classifiers only identify candidate
lines. Use literal or regex search for exact identifiers and uncommon formats.

Use `--related` to rank exact evidence lines by the words in a natural-language
question. The ranker ignores punctuation, splits identifiers on underscores,
and gives more weight to terms that appear on fewer lines. Ranked results
are bounded by `--limit` and the same source-text cap as literal search.
Use `--regex` for patterns and `--after` for literal or regex pagination.
In MCP, use `related: true`.

These commands work no matter how you opened your client. The Codex API relay has its own artifact store and exposes the same recovery commands through `hc-proxy`. [Relay reference](proxy.md)

---

## Evidence over MCP

Launch `hc-hooks skills mcp --evidence-workspace /absolute/path/to/project`
to add the optional read-only `artifact_evidence` tool to the skills server.
Pass the recovery ID as `ref`. Pass `query` for literal search, `regex: true`
for RE2, or `kind` for candidate diagnostics, paths or symbols. Use
`context` for surrounding lines and `after` to continue a page. Omit the
query and kind for artifact counts. The workspace is fixed at launch.
The MCP tool reads the hook store, and relay artifacts are accessible
with the corresponding `hc-proxy` commands.

## How output is shortened

The wrapper runs simple eligible commands such as `cargo test`, `go test`, `pytest`, `docker build`, `rg` and `gh` directly. Eligible commands that need shell syntax go through the shell path.

The parser folds repeated progress and passing test logs, groups search hits by file or directory, minifies JSON or formats uniform arrays as tables, and collapses repeated web navigation text. [Selection and recovery rules](../architecture/compaction-pipeline.md)

### Opt-in cost-aware router (`--router` / `HC_ROUTER=1`)

By default, `hc-hooks` uses only legacy backward-compatible folds. Pass `--router` to `hc-hooks handle` or `hc-hooks exec`, or set `HC_ROUTER=1`, to opt into the experimental cost-aware router:

- Evaluates candidate representations—including versioned `codec/v1/*` codecs (`codec/v1/table-schema`, `codec/v1/search-grouped`, `codec/v1/mixed-tests`, `codec/v1/path-prefix`, `codec/v1/diagnostics-columnar`)—using `CostPolicy` and `VerifyProtectedInvariants`, falling back to `literal` if invariants fail or token savings are insufficient.
- On `PreCompact` and `PostCompact` lifecycle events, emits an anchored `Checkpoint` manifest (`User Intent`, `Hard Constraints`, `Verified Decisions`, `Artifact Manifest`, `Negative Evidence`, `Next Step`) coordinated with `PlanPressureAndCheckpoint`.
- See [Adoption Decision Matrix](../architecture/context-router.md) for current readiness and gated live-provider benchmarks.

---

## Local state and verification

Run the recovery command from the same workspace. The hook store lives in `$HC_HOOKS_STATE_DIR` or `$XDG_STATE_HOME/hypercompact/hooks` (`~/.local/state/hypercompact/hooks` by default). State is scoped by agent and workspace, directories use mode `0700`, files use `0600`, and closed sessions expire after 24 hours. [State protections](../../SECURITY.md)

To check your build, run the Go tests and the loopback hooks smoke test from the repository root. The smoke test uses synthetic events for the Antigravity adapter.

```sh
go test -race -v ./...
go vet ./...
./install.sh /tmp/hc-install-test
python3 tests/hooks_smoke.py /tmp/hc-install-test/hc-hooks
python3 tests/hooks_smoke.py /tmp/hc-install-test/hypercomp
```

---

## Benchmarks

Local tests check that compacted output can be recovered exactly. Live tests also check task success, token use and estimated API cost with Claude Code and Codex. See the [benchmark results](../benchmarks/results.md) for examples, comparisons and limitations.
