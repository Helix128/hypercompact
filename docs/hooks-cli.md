# Official Hooks CLI (`hc-hooks`)

`hc-hooks` (`hypercomp hooks`) provides a single, ToS-compliant CLI for installing and running Hypercompact's official lifecycle hooks across **Claude Code**, **Codex CLI**, and **Antigravity (`agy`)**.

It does not intercept OAuth tokens, modify agent binaries, or route subscription traffic through HTTP proxies. Each agent runs unmodified using its official authentication and hook extension surface.

## Supported hook surfaces

| Agent | Hook events & mechanisms | Config location (`--scope user` / `--scope project`) | Notes |
| --- | --- | --- | --- |
| **Claude Code** (`claude`) | `SessionStart` (`additionalContext`), `PostToolUse` (`updatedToolOutput` for `Bash`, `Grep`, `Glob`, `WebFetch`, `mcp__*`), `PostToolUseFailure`, `PreCompact`, `PostCompact` (`additionalContext`) | `~/.claude/settings.json` / `.claude/settings.json` | Replaces tool output after completion; re-injects recoverable `hc-hooks show` IDs after `/compact`. |
| **Codex CLI** (`codex`) | `SessionStart`, `SubagentStart` (`additionalContext`), `PreToolUse` (`updatedInput.command`), `PreCompact`, `PostCompact` | `~/.codex/hooks.json` / `.codex/hooks.json` | Wraps eligible build/test commands via `hc-hooks exec`. Under `--sandbox read-only`, state writes cannot persist so `hc-hooks exec` fails open and prints the literal output. |
| **Antigravity** (`agy`) | `SessionStart` (`injectSteps`), `PreToolUse` (`overwrite.CommandLine` with `"decision": "ask"`), `PostInvocation` (zero-token `user_markdown` badge) | `~/.gemini/config/plugins/hypercompact/` / `.agents/plugins/hypercompact/` | Ships `plugin.json` + `hooks.json`. Preserves user permission prompts and sandbox rules. |

## Deterministic parsers

- **Shell logs (`Bash` / `run_command`)**: `cargo build|check|test|clippy`, `go test|build|vet`, `pytest`, `npm|pnpm` test/build/install, `vitest`, `jest`, `tsc`, `eslint`, `docker build`, `git log|status`. Folds passing Cargo/Go/pytest/JS test suites and benign build progress while preserving all diagnostics, nonzero exit codes, and `git diff`.
- **Search (`Grep` / `Glob` in Claude Code)**: groups grep hits by file and glob paths by directory.
- **Structured (`mcp__*` in Claude Code)**: minifies strict JSON or formats uniform object arrays as compact tables.
- **Web (`WebFetch` in Claude Code)**: collapses repeated blank lines and boilerplate navigation runs.

## Commands

```sh
./install.sh
hypercomp hooks doctor
hypercomp hooks status
hypercomp hooks install all --scope user --mode compact
```

| Command | Purpose |
| --- | --- |
| `hypercomp hooks install <claude\|codex\|agy\|all> [--scope user\|project] [--dir PATH] [--mode observe\|compact]` | Non-destructively installs Hypercompact's official hooks while preserving existing user hooks and settings. |
| `hypercomp hooks uninstall <claude\|codex\|agy\|all> [--scope user\|project] [--dir PATH]` | Removes only Hypercompact's hook entries or AGY plugin directory. |
| `hypercomp hooks status [--scope user\|project] [--dir PATH] [--json]` | Displays installed CLIs, hook surfaces, config paths, and active mode. |
| `hypercomp hooks doctor [--json]` | Checks `claude`, `codex`, and `agy` availability and state directory health. |
| `hypercomp hooks show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude\|codex\|agy]` | Recovers the exact original output (or inclusive 1-based line range) from workspace-scoped session state. |
| `hypercomp hooks stats [--session ID] [--agent claude\|codex\|agy]` | Prints local hook counters (eligible events, changed events, bytes before/after, native compactions). |
| `hypercomp hooks sessions [--agent claude\|codex\|agy] [--json]` | Lists active workspace sessions. |

You can also use `hypercomp agy` to launch unmodified `agy`, or `hypercomp agy install|uninstall|status|show|stats|sessions|doctor` for Antigravity-specific hook management.

## Local state & verification

State is stored privately (`0700` dirs, `0600` files) under `$HC_HOOKS_STATE_DIR` or `$XDG_STATE_HOME/hypercompact/hooks` (`~/.local/state/hypercompact/hooks`), scoped by agent and workspace, with a 24-hour TTL after close.

To reproduce all unit and integration tests:

```sh
go test -race -v ./...
go vet ./...
./install.sh /tmp/hc-install-test
python3 tests/hooks_smoke.py /tmp/hc-install-test/hc-hooks
python3 tests/hooks_smoke.py /tmp/hc-install-test/hypercomp
```
