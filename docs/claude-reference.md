# Claude Code hook reference

Claude Code calls `hc-hooks handle claude` for lifecycle events. A regular Claude Code session loads the configuration written by `hypercomp hooks install claude`. The one-run launcher supplies a smaller set of hooks through `--settings`. [Claude Code setup](claude-usage.md)

## Hook contract

| Event | Behavior |
| --- | --- |
| `SessionStart` | Adds a short context hint describing how to recover compacted output. |
| `PostToolUse` for `Bash` | May replace the `stdout` field for an eligible successful foreground command. It preserves stderr and other fields. |
| `PostToolUse` for `Grep`, `Glob`, `WebFetch`, `WebSearch`, and `mcp__*` | Extracts supported textual output, compacts it if the selected deterministic view meets the thresholds, and returns it in the corresponding recognized shape. |
| `PostToolUseFailure` | Records a tool failure. |
| `PreCompact` / `PostCompact` | Records native compaction events. `PostCompact` can return recent recovery references. |

The handler returns `{}` for malformed or unsupported events. It requires a session ID and a matching working directory before touching session state. Claude Code retains control of permissions, execution, authentication, and native context compaction.

## Eligibility and safety

Shell output is considered only for successful foreground calls whose command passes `CanCompactBashCommand`. The policy rejects multiline commands, heredocs, background jobs, interactive tools, file readers, diff commands, and commands mentioning `hc-hooks`, `hypercomp`, or `hc-proxy`. Failed commands and unfamiliar response shapes pass through unchanged.

The parser handles build and test logs, searches, web boilerplate, JSON, and repetitive or very large text. Output stays literal if it falls outside the byte range, contains invalid UTF-8, or misses the required savings. Each compacted view carries a recovery reference. `hc-hooks show` verifies and returns the original, with an optional inclusive line range starting at 1.

## Source map

- Event parsing and output shaping in the [Claude protocol adapter](../internal/adapters/protocol/claude/hooks.go).
- [Command eligibility and wrapping policy](../internal/domain/policy/command.go)
- [Hook installation and configuration paths](../internal/adapters/installer/install.go)
- [Session persistence and exact recovery](../internal/adapters/storage/fs/store.go)
- [CLI commands](../internal/adapters/cli/hookscli/cli.go)
