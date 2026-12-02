# Official Hooks CLI (`hc-hooks`)

`hc-hooks` (`hypercomp hooks`) provides a single, ToS-compliant CLI for installing and running Hypercompact's official lifecycle hooks across **Claude Code**, **Codex CLI**, and **Antigravity (`agy`)**.

See the repository [architecture overview](../ARCHITECTURE.md) for package boundaries and runtime flows.

It does not intercept OAuth tokens, modify agent binaries, or route subscription traffic through HTTP proxies. Each agent runs unmodified using its official authentication and hook extension surface.

## Supported hook surfaces

| Agent | Hook events & mechanisms | Config location (`--scope user` / `--scope project`) | Notes |
| --- | --- | --- | --- |
| **Claude Code** (`claude`) | `SessionStart` (`additionalContext`), `PostToolUse` (`updatedToolOutput` for `Bash`, `Grep`, `Glob`, `WebFetch`, `WebSearch`, `mcp__*`), `PostToolUseFailure`, `PreCompact`, `PostCompact` (`additionalContext`) | `~/.claude/settings.json` / `.claude/settings.json` | Replaces tool output after completion; re-injects recoverable `hc-hooks show` IDs after `/compact`. |
| **Codex CLI** (`codex`) | `SessionStart`, `SubagentStart` (`additionalContext`), `PreToolUse` (`updatedInput.command`), `PreCompact`, `PostCompact` | `~/.codex/hooks.json` / `.codex/hooks.json` | Wraps eligible build/test commands via `hc-hooks exec`. Under `--sandbox read-only`, state writes cannot persist so `hc-hooks exec` fails open and prints the literal output. |
| **Antigravity** (`agy`) | `SessionStart` (`injectSteps`), `PreToolUse` (`overwrite.CommandLine` with `"decision": "ask"`), `PostInvocation` (zero-token `user_markdown` badge) | `~/.gemini/config/plugins/hypercompact/` / `.agents/plugins/hypercompact/` | Ships `plugin.json` + `hooks.json`. Preserves user permission prompts and sandbox rules. |

## Deterministic parsers

- **Shell logs (`Bash` / `run_command`)**: fast direct-exec for `cargo`, `go`, `pytest`, `npm|pnpm`, `vitest`, `jest`, `tsc`, `eslint`, `docker build`, `git log|status|grep`, `rg`, `grep`, `find`, `fd`, `gh`, plus a safe `--shell` wrapper and generic fallback (`foldAuto` -> `foldGeneric`) for any other non-interactive command. Folds passing suites, build progress, JSON, search output, template-repetitive logs, and massive unstructured outputs while preserving all diagnostics, nonzero exit codes, `hc-hooks show` recovery commands, diffs, and file readers (`cat`, `head`, `tail`, `sed`).
- **Search (`Grep` / `Glob` / `rg` / `find` / `fd`)**: groups grep hits by file and paths by directory, factoring out common `# root:` directory prefixes.
- **Structured (`mcp__*` and JSON CLI outputs)**: minifies strict JSON or formats uniform object arrays as compact tables, falling back to generic folding if needed.
- **Web (`WebFetch` / `WebSearch`)**: collapses repeated blank lines and boilerplate navigation runs, falling back to generic folding if needed.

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

## Benchmarks

- **Local deterministic suite** (`tests/hooks_bench.py`, saved in `docs/benchmarks/hooks-local-2026-12-01.json`): 45 rows across 17 cases (5 iterations each). All 36 compacted rows across `claude`, `codex`, and `agy` achieved 100% exact `hc-hooks show` recovery and all 9 control rows (`literal-control`, `git-diff`, `failing-test`) remained untouched (`0.0%` change, exit codes preserved). Aggregate compacted payload dropped from `303,376` to `112,413` bytes (`62.95%` reduction), with `17.93 ms` median `p50` latency (`generic-log` `96.46%`, `cargo-progress` `94.72%`, `build-progress` `94.14%`, `web-boilerplate` `86.55%`, `go-tests` `71.9%`, `find-paths` `70.75%`, `gh-json` `62.32%`, `generic-huge` `61.0%`, `rg-search` `53.1%`, `grep-hits` `53.1%`, `mcp-json` `43.24%`, `cargo-tests` `30.15%`, `pytest` `23.96%`, `vitest` `23.51%`).
- **Live Codex CLI** (`tests/codex_hooks_eval.py`, saved in `docs/benchmarks/codex-hooks-2026-12-01.jsonl`, `gpt-6.2-sol` / `low`): `cargo-progress` passed in both arms, reducing presented stdout from `8,216` to `355` bytes and input tokens from `52,615` to `51,264` (`8.15s` vs `8.83s`). The remaining 3 cases (`go-tests`, `pytest`, `literal-control`) exited early after the Codex account hit its usage limit.
- **Live Claude Code** (`tests/claude_caveman_eval.py`, saved in `docs/benchmarks/claude-hooks-2026-12-01.jsonl`, `claude-sonnet-4-6`): all 6 trials passed with exact answers (`cargo-progress`: `22,952 -> 21,409` total input tokens, `8,139 -> 278` stdout bytes; `cargo-tests`: `25,780 -> 24,214` total input tokens, `11,754 -> 7,076` stdout bytes; `literal-control`: `23,294 -> 23,287` total input tokens, `0` changed events).
