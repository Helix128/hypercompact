# Claude Code hook reference

Claude Code calls `hypercomp handle claude` for its lifecycle events. A regular session loads the configuration written by `hypercomp hooks install claude`, and the one-run launcher passes a smaller set of hooks through `--settings`. [Claude Code setup](../guides/claude.md)

---

## Hook contract

| Event | Behavior |
| --- | --- |
| `SessionStart` | On ordinary startup, adds a recovery hint. On `source: compact`, restores up to eight local recovery IDs and eight recorded non-zero shell exits when available. |
| `PreToolUse` for `Bash` | Rewrites an eligible foreground command through `updatedInput.command` so that its output goes through `hypercomp exec`. Persistent-effect commands (see below) stay unwrapped so `PostToolUse` sees the command and exit code. |
| `PostToolUse` for `Bash` | May replace the `stdout` field of an eligible foreground command. Keeps stderr and other fields. When `exitCode` is present and non-zero, the folded view starts with `[hypercompact: exit=N]`; codes of 128 and above add `terminated by signal; output may be partial`. |
| `PostToolUse` for `Grep`, `Glob`, `WebFetch`, `WebSearch` and `mcp__*` | Extracts supported text output, compacts it if the selected view meets the thresholds, and returns it in the matching recognized shape |
| `PostToolUseFailure` | Records a tool failure and captures a reported `Exit code N` for `Bash`. The restored context omits commands, error text and tool output. |
| `PreCompact` | Records the event and emits plain-text summary guidance that respects manual focus and asks Claude to retain decisions, constraints and test outcomes. |
| `PostCompact` | Records the event and returns `{}`. |

For malformed or unsupported events the handler returns `{}`. It needs a session ID and a matching working directory before it touches session state. Claude Code keeps control of permissions, execution, authentication and its own context compaction.

---

## Eligibility and safety

Shell output is considered only for foreground calls whose command passes `CanCompactBashCommand`. The policy rejects

- multiline commands, heredocs and background jobs;
- interactive tools, file readers and diff commands;
- commands that mention `hypercomp`, or the legacy `hc-hooks` and `hc-proxy` names.

Background calls, interrupted calls and unfamiliar response shapes pass through unchanged. Failed commands use the existing failure-aware fold. Passing-suite grouping and repeat references require a complete green report and empty separate stderr.

A successful persistent-effect command folds to one status line plus a recovery pointer, keeping every diagnostic or exit-status line and the final summary line. `policy.PersistentEffect` covers dependency installs such as `npm install` or `pip install`, builds such as `cargo build`, `go build` or `make`, and `git add`, `commit`, `fetch`, `pull`, `push` and similar. Verbose or dry-run flags, pipes and chains, failures, diffs and file readers get the normal treatment. The shortcut applies only when `exitCode` is present and 0, and only if the view keeps every protected invariant (paths, versions, numbers with units and so on). Otherwise the regular fold applies.

The parser handles build and test logs, searches, web boilerplate, JSON, and repetitive or very large text. Output stays literal if it falls outside the byte range, contains invalid UTF-8 or does not save enough. Every compacted view carries a 12-hex recovery reference, and `hypercomp show` verifies and returns the original, with an optional inclusive line range starting at 1.

---

## Source map

| Area | Code |
| --- | --- |
| Event parsing and output shaping | [Claude protocol adapter](../../internal/adapters/protocol/claude/hooks.go) |
| Command eligibility and wrapping | [Policy](../../internal/domain/policy/command.go) |
| Hook installation and config paths | [Installer](../../internal/adapters/installer/install.go) |
| Session persistence and exact recovery | [Filesystem store](../../internal/adapters/storage/fs/store.go) |
| CLI commands | [hookscli](../../internal/adapters/cli/hookscli/cli.go) |
