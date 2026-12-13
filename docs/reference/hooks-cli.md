# Hooks and plugins

`hypercomp hooks` installs and manages Hypercompact's integrations with Claude Code, Codex CLI and Antigravity. Each client loads the hook or plugin from its own configuration when a session starts.

## Install the hooks

Register the hooks for Codex (or substitute `claude` or `agy`):

```sh
hypercomp hooks install codex
```

Check installation status across all clients:

```sh
hypercomp hooks status
```

Pass `--scope project` to install in the current checkout, `--dir PATH` to target a different checkout, or `--mode observe` to record eligible output without changing it (the default mode is `compact`). See [build and install](../../README.md#install-and-launch).

## Supported hook surfaces

| Agent | Hook events and mechanisms | Config location (`--scope user` / `--scope project`) | Notes |
| --- | --- | --- | --- |
| Claude Code (`claude`) | `SessionStart` (`additionalContext`), `PreToolUse` (`updatedInput.command`) for `Bash`, `PostToolUse` (`updatedToolOutput` for `Bash`, `Grep`, `Glob`, `WebFetch`, `WebSearch`, `mcp__*`), `PostToolUseFailure`, `PreCompact`, `PostCompact` (`additionalContext`) | `~/.claude/settings.json` / `.claude/settings.json` | Replaces tool output after completion. Returns recovery IDs after `/compact`. Verify delivery in your client version. |
| Codex CLI (`codex`) | `SessionStart`, `SubagentStart` (`additionalContext`), `PreToolUse` (`updatedInput.command`), `PreCompact`, `PostCompact` | `~/.codex/hooks.json` / `.codex/hooks.json` | Wraps eligible shell commands with `hypercomp exec`. Prints the original output when the sandbox blocks its state writes. |
| Antigravity (`agy`) | `SessionStart` (`injectSteps`), `PreToolUse` (`overwrite.CommandLine` with `"decision": "ask"`), `PostInvocation` (`user_markdown` badge) | `~/.gemini/config/plugins/hypercompact/` / `.agents/plugins/hypercompact/` | Ships `plugin.json` and `hooks.json`. Keeps user permission prompts and sandbox rules. |

## Commands

- `hypercomp hooks install <claude|codex|agy|all> [--scope user|project] [--dir PATH] [--mode observe|compact]` installs Hypercompact's hooks without touching your existing hooks and settings.
- `hypercomp hooks uninstall <claude|codex|agy|all> [--scope user|project] [--dir PATH]` removes only Hypercompact's hook entries or AGY plugin directory.
- `hypercomp hooks status [--scope user|project] [--dir PATH] [--json]` shows installed CLIs, a partial event summary, config paths, and the active mode.
- `hypercomp hooks doctor [--json]` checks that `claude`, `codex`, and `agy` are available and reports the state directory.
- `hypercomp hooks show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude|codex|agy] [--dir PATH]` recovers the exact original output, or an inclusive 1-based line range, from workspace-scoped session state. Hook sessions mint 12-hex IDs. `REF_ID` may be any unique prefix of at least 8 hex digits, and older 32-hex IDs still work. A prefix that matches more than one stored original fails with an explicit ambiguity error; pass more digits or `--session`.
- `hypercomp facts <REF_ID> [--dir PATH]` reports byte and line counts and heuristic evidence counts without returning source text.
- `hypercomp search <REF_ID> [--dir PATH] [--regex|--related] [--kind diagnostics|paths|symbols] [--limit N] [--after LINE] [--] [QUERY]` finds exact original lines by literal or RE2 query. Use a kind alone to browse candidate evidence.
- `hypercomp around <REF_ID> [--dir PATH] [--context N] [search options] [--] [QUERY]` returns matching lines with their original neighborhoods (defaults to two lines on either side).
- `hypercomp hooks stats [--session ID] [--agent claude|codex|agy] [--dir PATH]` prints local counters: eligible events, changed events, bytes before and after, and native compactions.
- `hypercomp hooks sessions [--agent claude|codex|agy] [--dir PATH] [--json]` lists active workspace sessions.

When `hypercomp exec` prints a folded view of a non-zero exit, it ends with `[hypercompact: exit=N]`; codes of 128 and above add `terminated by signal; output may be partial`.

The evidence commands accept the same `--session` and `--agent` selectors and the same ID prefixes as `show`. Searches are case-sensitive by default; use `--` before a query starting with a dash.

Results come back as JSON with 1-based line ranges. Each page returns up to 10 matches and up to 8 KiB of source text (pass the returned `next_after` as `--after` to paginate). If a single range exceeds 8 KiB, the response gives its bounds and omitted byte count so you can read smaller slices with `show --lines FIRST:LAST`. Heuristic classifiers only index candidate lines, so use literal or regex search for exact identifiers and uncommon formats.

Use `--related` (or `related: true` in MCP) to rank exact evidence lines by the words in a natural-language question. The ranker ignores punctuation, splits identifiers on underscores, and weights rare terms higher while honoring `--limit` and the 8 KiB page cap.

These commands work no matter how you opened your client. The Codex API relay has its own artifact store and exposes the same recovery commands through `hypercomp proxy`. See the [relay reference](proxy.md).

## Evidence over MCP

Launch the skills server with `--evidence-workspace` to add the optional read-only `artifact_evidence` tool fixed to that workspace:

```sh
hypercomp skills mcp --evidence-workspace /absolute/path/to/project
```

Pass the recovery ID as `ref`. Supply `query` for literal search, `regex: true` for RE2, or `kind` for candidate diagnostics, paths, or symbols. Use `context` for surrounding lines and `after` to continue a page, or omit `query` and `kind` for artifact counts. The MCP tool reads the hook store; relay artifacts are read through `hypercomp proxy`.

## How output is shortened

The wrapper runs simple eligible commands such as `cargo test`, `go test`, `pytest`, `docker build`, `rg` and `gh` directly, and sends eligible commands that use shell syntax through the shell.

The parser folds repeated progress and passing test logs, groups search hits by file or directory, formats uniform arrays as tables, and collapses repeated web navigation text. See [selection and recovery rules](../architecture/compaction-pipeline.md).

### Opt-in cost-aware router (`--router` / `HC_ROUTER=1`)

The router and its `CostPolicy` apply only when hooks run with the router enabled (`--router` or `HC_ROUTER=1`); without it, `PreCompact`/`PostCompact` emit no `Checkpoint` manifest and folds come only from the legacy path. The `ast` fold kind (Go declaration skeleton) is not selected by the hooks by default: the Claude hook and `exec` paths only pass the kinds `failing-test`, `persistent`, `search`, `web` and `mcp` (or empty for auto-detection), and the auto-detection fold does not choose `ast`.

By default, `hypercomp` uses only the legacy folds. Pass `--router` to `hypercomp handle` or `hypercomp exec`, or set `HC_ROUTER=1`, to enable the cost-aware router.

When enabled, the router evaluates candidate views, including the versioned `codec/v1/*` codecs (`codec/v1/table-schema`, `codec/v1/search-grouped`, `codec/v1/mixed-tests`, `codec/v1/path-prefix` and `codec/v1/diagnostics-columnar`), using `CostPolicy` and `VerifyProtectedInvariants`. It falls back to `literal` if any invariant fails or the token savings are too small. On `PreCompact` and `PostCompact` lifecycle events, it also emits an anchored `Checkpoint` manifest (`User Intent`, `Hard Constraints`, `Verified Decisions`, `Artifact Manifest`, `Negative Evidence`, `Next Step`) coordinated with `PlanPressureAndCheckpoint`. See [context router status](../architecture/context-router.md) for readiness and gated live-provider benchmarks.

## Local state and verification

Run recovery commands from the same workspace. The hook store lives in `$HC_HOOKS_STATE_DIR` or `$XDG_STATE_HOME/hypercompact/hooks` (`~/.local/state/hypercompact/hooks` by default). State is scoped by agent and workspace, directories use mode `0700`, files use `0600`, and closed sessions expire after 24 hours. See [state protections](../../SECURITY.md).

<details>
<summary>Local Go and smoke test commands</summary>

Run the Go race suite:

```sh
go test -race -v ./...
```

Run `go vet`:

```sh
go vet ./...
```

Install into a temporary directory:

```sh
./install.sh /tmp/hc-install-test
```

Run the hooks smoke test against `hypercomp`:

```sh
python3 tests/hooks_smoke.py /tmp/hc-install-test/hypercomp
```

</details>

## Benchmarks

Local tests verify exact byte recovery. Live tests measure task success, token use and estimated API cost with Claude Code and Codex. See [benchmark results](../benchmarks/results.md).
