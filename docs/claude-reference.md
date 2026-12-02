# Claude Code hook reference

Hypercompact integrates with Claude Code through the official hooks installed by `hypercomp hooks install claude`. The [usage guide](claude-usage.md) covers setup, and the [hooks CLI reference](hooks-cli.md) covers installation and recovery commands.

## Hook contract

| Event | Behavior |
| --- | --- |
| `SessionStart` | Adds a short context hint describing how to recover compacted output. |
| `PostToolUse` for `Bash` | For eligible successful foreground commands, may replace only the `stdout` field in `updatedToolOutput`; stderr and other fields are preserved. |
| `PostToolUse` for `Grep`, `Glob`, `WebFetch`, `WebSearch`, and `mcp__*` | Extracts supported textual output, compacts it if the selected deterministic view meets the thresholds, and returns it in the corresponding recognized shape. |
| `PostToolUseFailure` | Records a tool failure; does not rewrite the result. |
| `PreCompact` / `PostCompact` | Records Claude Code native compaction counters; `PostCompact` can reintroduce recent recovery references. |

The handler returns `{}` for malformed or unsupported events. It requires a session ID and a matching working directory before touching session state. Claude Code retains control of permissions, execution, authentication, and native context compaction.

## Eligibility and safety

Shell output is considered only for successful foreground calls whose command passes `CanCompactBashCommand`. The policy rejects multiline commands, heredocs, background jobs, interactive tools, file readers, diff commands, and commands mentioning `hc-hooks`, `hypercomp`, or `hc-proxy`. Failed commands and unfamiliar response shapes pass through unchanged.

The shared compactors handle recognized build/test logs, searches, web boilerplate, JSON, and generic repetitive or very large text. Inputs outside the supported byte range, invalid UTF-8, or outputs whose view does not save enough bytes and percentage remain literal. Any changed output carries a recovery reference; `hc-hooks show` verifies and returns the exact stored original, optionally by an inclusive one-based line range.

## Source map

- Event parsing and output shaping in the [Claude protocol adapter](../internal/adapters/protocol/claude/hooks.go).
- Command eligibility and wrapping policy: [`internal/domain/policy/command.go`](../internal/domain/policy/command.go)
- Hook installation and configuration paths: [`internal/adapters/installer/install.go`](../internal/adapters/installer/install.go)
- Session persistence and exact recovery: [`internal/adapters/storage/fs/store.go`](../internal/adapters/storage/fs/store.go)
- CLI commands: [`internal/adapters/cli/hookscli/cli.go`](../internal/adapters/cli/hookscli/cli.go)
