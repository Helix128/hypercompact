# Use Hypercompact with Claude Code

Hypercompact uses Claude Code's official lifecycle hooks. Install and inspect them with `hypercomp hooks`; the shared [hooks CLI guide](hooks-cli.md) covers installation, status, recovery and state. Claude Code keeps its own authentication and transport.

## Install and run

```sh
./install.sh
hypercomp hooks doctor
hypercomp hooks install claude --scope user --mode compact
hypercomp hooks status
hypercomp claude
```

The installer preserves existing Claude settings and adds the Hypercompact hook entries. Use `--scope project` to install under `.claude/settings.json`. Install with `--mode observe` to record eligible output without changing it.

The Claude `PostToolUse` hook can compact successful foreground Bash output and supported search, web, and MCP outputs. Shell commands must pass the safety checks; file readers, diffs, interactive commands, failures, and unrecognized output remain unchanged. Compaction is deterministic and only replaces an output when the view meets the size and savings thresholds. See [the compaction overview](claude-compaction.md).

When output is compacted, the marker includes a recovery command. For example:

```sh
hc-hooks show 0123456789abcdef0123456789abcdef
hc-hooks show 0123456789abcdef0123456789abcdef --lines 2:41
hypercomp hooks stats
```

`--lines` uses inclusive, one-based line numbers. Recovery is scoped to the local session and workspace. The [hooks CLI guide](hooks-cli.md#local-state--verification) describes storage and retention.

## Smoke test

```sh
python3 tests/claude_code_smoke.py /path/to/hypercomp
```

The smoke test exercises Claude Code's hook integration using a temporary home and a local fixture. It does not call the production Anthropic API. The local hook benchmark and live evaluation notes are in [hooks-cli.md](hooks-cli.md#benchmarks).
