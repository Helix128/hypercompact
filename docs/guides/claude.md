# Claude Code

[Hypercompact](../../README.md) · [Documentation](../README.md) · [Setup](setup.md)

The default installer registers hooks for installed clients. If you skipped setup, run `hypercomp hooks install claude`. Add `--scope project` for one repository or `--mode observe` to measure eligible output without changing it.

Check registration and open a new session. Review any hook prompts in the client.

```sh
hypercomp hooks status
claude
```

## What Claude sees

After a tool runs, the `PostToolUse` hook can swap eligible output for a shorter view. For Bash it changes the recognized stdout field and leaves stderr alone. The hook also handles supported search, web, and MCP output while Claude Code keeps running the tools under its own permissions. See the [hook contract](../reference/claude-hooks.md).

Before native compaction, Claude receives plain-text guidance to preserve your focus, decisions and test outcomes. When the session resumes after compaction, it can recover up to eight local references and eight recorded non-zero shell exits. `PostCompact` only records the lifecycle event.

## Try the hooks for one run

The one-run launcher injects temporary `PreToolUse`, `PostToolUse`, `PreCompact` and `PostCompact` settings, plus `PostToolUseFailure` for Bash and `SessionStart` for compaction resumes. Claude Code receives these through `--settings`.

Launch one compacted session:

```sh
hypercomp claude --mode compact
```

Launch one observe-only session to compare counters without modifying tool output:

```sh
hypercomp claude --mode observe
```

Plain `hypercomp claude` opens Claude Code as usual.

## Recover output

Copy the `hypercomp show` ID from any compacted result and run it from the same workspace.

Recover the full original output:

```sh
hypercomp show 0123456789ab
```

Fetch only a 1-based inclusive line range:

```sh
hypercomp show 0123456789ab --lines 2:41
```

To inspect the saved artifact without dumping all of it, use `facts`, `search`, or `around`:

```sh
hypercomp search 0123456789ab "FAILED"
```

Check how many bytes the hooks saved in your Claude sessions:

```sh
hypercomp hooks stats --agent claude
```

See [local state and verification](../reference/hooks-cli.md#local-state-and-verification) for state paths and permissions.

## Verification and measurement

The Claude Code smoke test runs against a local Messages API fixture with temporary config and credentials.

Build the binaries into a temporary folder:

```sh
./install.sh /tmp/hypercompact-bin
```

Run the smoke test:

```sh
python3 tests/claude_code_smoke.py /tmp/hypercompact-bin/hypercomp
```

It compares native output, observe mode, and compact mode, then checks that recovery returns the exact original. For saved measurements, see [benchmark results](../benchmarks/results.md).
