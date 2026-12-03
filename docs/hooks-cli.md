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

[Build and install](../README.md#install-and-launch)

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
| `hypercomp hooks stats [--session ID] [--agent claude\|codex\|agy]` | Prints local counters: eligible events, changed events, bytes before and after, native compactions |
| `hypercomp hooks sessions [--agent claude\|codex\|agy] [--json]` | Lists active workspace sessions |

These commands work no matter how you opened your client. If you use the Codex API relay, recover its output with `hc-proxy show`. [Relay reference](proxy.md)

---

## How output is shortened

The wrapper runs simple eligible commands such as `cargo test`, `go test`, `pytest`, `docker build`, `rg` and `gh` directly. Eligible commands that need shell syntax go through the shell path.

The parser folds repeated progress and passing test logs, groups search hits by file or directory, minifies JSON or formats uniform arrays as tables, and collapses repeated web navigation text. [Selection and recovery rules](compaction-pipeline.md)

---

## Local state and verification

Run the recovery command from the same workspace. The hook store lives in `$HC_HOOKS_STATE_DIR` or `$XDG_STATE_HOME/hypercompact/hooks` (`~/.local/state/hypercompact/hooks` by default). State is scoped by agent and workspace, directories use mode `0700`, files use `0600`, and closed sessions expire after 24 hours. [State protections](../SECURITY.md)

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

Local tests check that compacted output can be recovered exactly. Live tests also check task success, token use and estimated API cost with Claude Code and Codex. See the [benchmark results](benchmark-costs.md) for examples, comparisons and limitations.
