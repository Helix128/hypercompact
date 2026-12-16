# Hooks and plugins

`hypercomp hooks` installs and manages Hypercompact's integrations with Claude Code, Codex CLI, Antigravity and OpenCode. Each client loads the hook or plugin from its own configuration when a session starts.

## Install the hooks

Register the hooks for Codex (or substitute `claude`, `agy` or `opencode`):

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
| Claude Code (`claude`) | `SessionStart` (`additionalContext`), `PreToolUse` (`updatedInput.command`) for `Bash`, `PostToolUse` (`updatedToolOutput` for `Bash`, `Grep`, `Glob`, `WebFetch`, `WebSearch`, `mcp__*`), `PostToolUseFailure`, `PreCompact` (plain text), `PostCompact` | `~/.claude/settings.json` / `.claude/settings.json` | Replaces eligible output after completion. Records reported Bash exits. |
| Codex CLI (`codex`) | `SessionStart`, `SubagentStart` (`additionalContext`), `PreToolUse` (`updatedInput.command`), `PreCompact`, `PostCompact` | `~/.codex/hooks.json` / `.codex/hooks.json` | Wraps eligible shell commands with `hypercomp exec` and preserves their exit codes. Prints the original output when the sandbox blocks its state writes. |
| Antigravity (`agy`) | `SessionStart` (`injectSteps`), `PreToolUse` (`overwrite.CommandLine` with `"decision": "ask"`), `PostInvocation` (`user_markdown` badge) | `~/.gemini/config/plugins/hypercompact/` / `.agents/plugins/hypercompact/` | Ships `plugin.json` and `hooks.json`. Keeps user permission prompts and sandbox rules. |
| OpenCode (`opencode`) | tool `execute.after` (replaces `result.content` for `shell`, `grep`, `glob`, `webfetch`, `websearch` and MCP tools; records failed calls), session `context` (system text), session `compaction` (system text) | `~/.config/opencode/plugins/hypercompact.js` (or `$XDG_CONFIG_HOME/opencode/...`) / `.opencode/plugins/hypercompact.js` | A single dependency-free plugin file. Adds the `hypercompact-skills` MCP server when none is configured. Install and uninstall refuse to touch a `hypercompact.js` that Hypercompact did not write. |

After manual or automatic compaction, Claude and Codex `SessionStart` events with `source: compact` can restore up to eight recovery IDs and eight recorded non-zero shell exits from the same session. The restored context contains only IDs and exit codes. `PostCompact` records the event and returns `{}`. Claude's `PreCompact` emits plain text asking the native summary to preserve the user's focus, decisions, constraints and test outcomes.

## Commands

- `hypercomp hooks install <claude|codex|agy|opencode|all> [--scope user|project] [--dir PATH] [--mode observe|compact]` installs Hypercompact's hooks without touching your existing hooks and settings.
- `hypercomp hooks uninstall <claude|codex|agy|opencode|all> [--scope user|project] [--dir PATH]` removes only Hypercompact's hook entries, AGY plugin directory or OpenCode plugin file.
- `hypercomp hooks status [--scope user|project] [--dir PATH] [--json]` shows installed CLIs, a partial event summary, config paths, and the active mode.
- `hypercomp hooks doctor [--json]` checks that `claude`, `codex`, `agy`, and `opencode` are available and reports the state directory.
- `hypercomp hooks show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude|codex|agy|opencode] [--dir PATH]` recovers the exact original output, or an inclusive 1-based line range, from workspace-scoped session state. Hook sessions mint 12-hex IDs. `REF_ID` may be any unique prefix of at least 8 hex digits, and older 32-hex IDs still work. A prefix that matches more than one stored original fails with an explicit ambiguity error; pass more digits or `--session`.
- `hypercomp facts <REF_ID> [--dir PATH]` reports byte and line counts and heuristic evidence counts without returning source text.
- `hypercomp search <REF_ID> [--dir PATH] [--regex|--related] [--kind diagnostics|paths|symbols] [--limit N] [--after LINE] [--] [QUERY]` finds exact original lines by literal or RE2 query. Use a kind alone to browse candidate evidence.
- `hypercomp around <REF_ID> [--dir PATH] [--context N] [search options] [--] [QUERY]` returns matching lines with their original neighborhoods (defaults to two lines on either side).
- `hypercomp hooks stats [--session ID] [--agent claude|codex|agy|opencode] [--dir PATH]` prints local counters: eligible events, changed events, bytes before and after, and native compactions.
- `hypercomp hooks sessions [--agent claude|codex|agy|opencode] [--dir PATH] [--json]` lists active workspace sessions.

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

The directory may be relative; it resolves against the server's working directory (the OpenCode plugin passes `.`). Pass the recovery ID as `ref`. Supply `query` for literal search, `regex: true` for RE2, or `kind` for candidate diagnostics, paths, or symbols. Use `context` for surrounding lines and `after` to continue a page, or omit `query` and `kind` for artifact counts. The MCP tool reads the hook store; relay artifacts are read through `hypercomp proxy`.

## How output is shortened

The wrapper runs simple eligible commands such as `cargo test`, `go test`, `pytest`, `docker build`, `rg` and `gh` directly, and sends eligible commands that use shell syntax through the shell.

The parser folds repeated progress, groups search hits and collapses repeated web navigation text. In Claude and Codex compact mode, fresh eligible pytest and Vitest results can group passing identifiers by prefix and numeric range. Homogeneous JSON records, including supported Claude MCP results, can share column keys and constant values. Saved views replay byte for byte.

An identical passing suite from a later call in the same session can reference earlier verified evidence if the shorter view saves enough after estimated cache reads and recovery. Failed and mixed suites keep their existing protections. A passing suite with separate stderr stays literal. See [selection and recovery rules](../architecture/compaction-pipeline.md).

### Opt-in cost-aware router (`--router` / `HC_ROUTER=1`)

Pass `--router` to `hypercomp handle` or `hypercomp exec`, or set `HC_ROUTER=1`, to enable experimental routing across additional candidates such as `codec/v1/search-grouped` and `codec/v1/diagnostics-columnar`. The router uses `CostPolicy` and `VerifyProtectedInvariants` and falls back to literal output when no candidate passes. The default native hook path already includes passing groups, JSON columns and the repeat decision. See [context router status](../architecture/context-router.md).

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
