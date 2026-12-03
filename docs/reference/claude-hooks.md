# Claude Code hook reference

Claude Code calls `hc-hooks handle claude` for lifecycle events. A regular session loads the configuration written by `hypercomp hooks install claude`. The one-run launcher supplies a smaller set of hooks through `--settings`. [Claude Code setup](../guides/claude.md)

---

## Hook contract

| Event | Behavior |
| --- | --- |
| `SessionStart` | Adds a short hint on how to recover compacted output |
| `PreToolUse` for `Bash` | Rewrites an eligible foreground command through `updatedInput.command` so that its output goes through `hc-hooks exec` |
| `PostToolUse` for `Bash` | May replace the `stdout` field of an eligible foreground command. Keeps stderr and other fields. |
| `PostToolUse` for `Grep`, `Glob`, `WebFetch`, `WebSearch` and `mcp__*` | Extracts supported text output, compacts it if the selected deterministic view meets the thresholds, and returns it in the matching recognized shape |
| `PostToolUseFailure` | Records a tool failure |
| `PreCompact` / `PostCompact` | Records native compaction events. `PostCompact` can return recent recovery references. |

For malformed or unsupported events the handler returns `{}`. It needs a session ID and a matching working directory before it touches session state. Claude Code keeps control of permissions, execution, authentication and native context compaction.

---

## Eligibility and safety

Shell output is considered only for foreground calls whose command passes `CanCompactBashCommand`. The policy rejects:

- multiline commands, heredocs and background jobs;
- interactive tools, file readers and diff commands;
- commands that mention `hc-hooks`, `hypercomp` or `hc-proxy`.

Background calls and unfamiliar response shapes pass through unchanged. Failed commands get the failing-test view, which keeps every failure and folds only passing test lines.

The parser handles build and test logs, searches, web boilerplate, JSON, and repetitive or very large text. Output stays literal if it falls outside the byte range, contains invalid UTF-8 or misses the required savings. Every compacted view carries a recovery reference, and `hc-hooks show` verifies and returns the original, with an optional inclusive line range starting at 1.

---

## Source map

| Area | Code |
| --- | --- |
| Event parsing and output shaping | [Claude protocol adapter](../../internal/adapters/protocol/claude/hooks.go) |
| Command eligibility and wrapping | [Policy](../../internal/domain/policy/command.go) |
| Hook installation and config paths | [Installer](../../internal/adapters/installer/install.go) |
| Session persistence and exact recovery | [Filesystem store](../../internal/adapters/storage/fs/store.go) |
| CLI commands | [hookscli](../../internal/adapters/cli/hookscli/cli.go) |
