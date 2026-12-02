# Official Hooks CLI (`hc-hooks`)

`hc-hooks` (`hypercomp hooks`) provides a single, ToS-compliant CLI for installing and running Hypercompact's official lifecycle hooks across **Claude Code**, **Codex CLI**, and **Antigravity (`agy`)**.

It does not intercept OAuth tokens, modify agent binaries, or route subscription traffic through HTTP proxies. Each agent runs unmodified using its official authentication and hook extension surface.

## Supported hook surfaces

| Agent | Hook event & mechanism | Config location (`--scope user` / `--scope project`) | Notes |
| --- | --- | --- | --- |
| **Claude Code** (`claude`) | `PostToolUse` (`updatedToolOutput`), `PreCompact`, `PostCompact` | `~/.claude/settings.json` / `.claude/settings.json` | Replaces `stdout` directly after `Bash` completes with exit code `0`. |
| **Codex CLI** (`codex`) | `PreToolUse` (`updatedInput.command`), `PreCompact`, `PostCompact` | `~/.codex/hooks.json` / `.codex/hooks.json` | Wraps eligible `cargo build\|check\|test` commands via `hc-hooks exec`. Under `--sandbox read-only`, state writes cannot persist so `hc-hooks exec` fails open and prints the literal output. |
| **Antigravity** (`agy`) | `PreToolUse` (`overwrite.CommandLine`) via official plugin | `~/.gemini/config/plugins/hypercompact/` / `.agents/plugins/hypercompact/` | Ships `plugin.json` + `hooks.json`. Uses `"decision": "ask"` so user permission prompts and sandbox rules remain intact. |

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
