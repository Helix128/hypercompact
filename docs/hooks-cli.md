# Hooks and plugins

`hypercomp hooks` runs `hc-hooks`, the CLI that installs and manages Hypercompact's integrations. The client loads the hook or plugin from its own configuration when you start a session.

## Install the hooks

After building Hypercompact, run the install command for the client you use.

```sh
hypercomp hooks install codex
hypercomp hooks status
```

This registers the Codex hooks for your user account. Open `codex` as usual when you're done. Use `claude` or `agy` as the install target for those clients. Use `--scope project` to install in the current checkout and `--dir PATH` to select a different checkout. The default mode is `compact`. Use `--mode observe` to record eligible output without changing it. [Build and install](../README.md#install-and-launch)

## Supported hook surfaces

| Agent | Hook events & mechanisms | Config location (`--scope user` / `--scope project`) | Notes |
| --- | --- | --- | --- |
| **Claude Code** (`claude`) | `SessionStart` (`additionalContext`), `PostToolUse` (`updatedToolOutput` for `Bash`, `Grep`, `Glob`, `WebFetch`, `WebSearch`, `mcp__*`), `PostToolUseFailure`, `PreCompact`, `PostCompact` (`additionalContext`) | `~/.claude/settings.json` / `.claude/settings.json` | Replaces tool output after completion; re-injects recoverable `hc-hooks show` IDs after `/compact`. |
| **Codex CLI** (`codex`) | `SessionStart`, `SubagentStart` (`additionalContext`), `PreToolUse` (`updatedInput.command`), `PreCompact`, `PostCompact` | `~/.codex/hooks.json` / `.codex/hooks.json` | Wraps eligible shell commands with `hc-hooks exec`. The wrapper prints the original output when the sandbox blocks its state writes. |
| **Antigravity** (`agy`) | `SessionStart` (`injectSteps`), `PreToolUse` (`overwrite.CommandLine` with `"decision": "ask"`), `PostInvocation` (zero-token `user_markdown` badge) | `~/.gemini/config/plugins/hypercompact/` / `.agents/plugins/hypercompact/` | Ships `plugin.json` + `hooks.json`. Preserves user permission prompts and sandbox rules. |

## Commands

| Command | Purpose |
| --- | --- |
| `hypercomp hooks install <claude\|codex\|agy\|all> [--scope user\|project] [--dir PATH] [--mode observe\|compact]` | Non-destructively installs Hypercompact's official hooks while preserving existing user hooks and settings. |
| `hypercomp hooks uninstall <claude\|codex\|agy\|all> [--scope user\|project] [--dir PATH]` | Removes only Hypercompact's hook entries or AGY plugin directory. |
| `hypercomp hooks status [--scope user\|project] [--dir PATH] [--json]` | Displays installed CLIs, hook surfaces, config paths, and active mode. |
| `hypercomp hooks doctor [--json]` | Checks `claude`, `codex`, and `agy` availability and state directory health. |
| `hypercomp hooks show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude\|codex\|agy]` | Recovers the exact original output (or inclusive 1-based line range) from workspace-scoped session state. |
| `hypercomp hooks stats [--session ID] [--agent claude\|codex\|agy]` | Prints local hook counters (eligible events, changed events, bytes before/after, native compactions). |
| `hypercomp hooks sessions [--agent claude\|codex\|agy] [--json]` | Lists active workspace sessions. |

The hook commands work independently of how you opened your client. If you use the Codex API relay, recover relay outputs with `hc-proxy show`. [Relay reference](proxy.md)

## How output is shortened

The wrapper runs simple eligible commands such as `cargo test`, `go test`, `pytest`, `docker build`, `rg`, and `gh` directly. It uses the shell path for eligible commands that need shell syntax. The parser folds repeated progress and passing test logs, groups search hits by file or directory, and minifies JSON or formats uniform arrays as tables. It can also collapse repeated web navigation text. [Selection and recovery rules](compaction-pipeline.md)

## Local state & verification

Run the recovery command from the same workspace. The hook store uses `$HC_HOOKS_STATE_DIR` or `$XDG_STATE_HOME/hypercompact/hooks` (`~/.local/state/hypercompact/hooks` by default). State is scoped by agent and workspace. Directories use mode `0700`, files use `0600`, and closed sessions expire after 24 hours. [State protections](../SECURITY.md)

Run the Go tests and the loopback hooks smoke test from the repository root. The smoke test uses synthetic events for the Antigravity adapter.

```sh
go test -race -v ./...
go vet ./...
./install.sh /tmp/hc-install-test
python3 tests/hooks_smoke.py /tmp/hc-install-test/hc-hooks
python3 tests/hooks_smoke.py /tmp/hc-install-test/hypercomp
```

## Benchmarks

The local suite ran 17 cases with five iterations per row. All 36 compacted rows recovered the exact original, and the nine control rows preserved output and exit codes. The compacted payload fell from 303,376 to 112,413 bytes, a 62.95% reduction. Median p50 latency was 17.93 ms. Run `tests/hooks_bench.py` to reproduce the suite and see the per-case breakdown. [Local results](benchmarks/hooks-local-2026-12-01.json)

The live Codex CLI run used `gpt-6.2-sol` at low effort. The Cargo progress case passed with and without the hook. It went from 8,216 to 355 bytes of presented stdout and from 52,615 to 51,264 input tokens. The runs took 8.15 and 8.83 seconds respectively. The remaining three cases exited early when the account hit its usage limit. [Codex raw results](benchmarks/codex-hooks-2026-12-01.jsonl) · [Runner](../tests/codex_hooks_eval.py)

The live Claude Code run used `claude-sonnet-4-6`. All six trials returned exact answers. The table shows the original and compacted result for each workload. [Claude raw results](benchmarks/claude-hooks-2026-12-01.jsonl) · [Runner](../tests/claude_caveman_eval.py)

| Workload | Total input tokens | Presented stdout |
| --- | --- | --- |
| Cargo progress | 22,952 to 21,409 | 8,139 to 278 bytes |
| Cargo tests | 25,780 to 24,214 | 11,754 to 7,076 bytes |
| Literal control | 23,294 to 23,287 | Unchanged |
