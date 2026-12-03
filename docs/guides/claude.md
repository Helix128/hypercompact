# Claude Code

Install the hooks once, then start Claude Code with its normal command.

Register the Hypercompact hooks for your user account:

```sh
hypercomp hooks install claude
```

Verify that Claude Code sees the hooks:

```sh
hypercomp hooks status
```

Launch Claude Code as usual:

```sh
claude
```

If `hypercomp` is missing, run [the installer](../../README.md#install-and-launch) first. The hook installer keeps your existing settings and only adds Hypercompact's entries. Pass `--scope project` to write into the current project's `.claude/settings.json` instead of user settings, or `--mode observe` to count eligible results while keeping them literal. See [scope and commands](../reference/hooks-cli.md).

## What Claude sees

After a tool runs, the `PostToolUse` hook can swap eligible output for a shorter view. For Bash it changes the recognized stdout field and leaves stderr alone. The hook also handles supported search, web, and MCP output while Claude Code keeps running the tools under its own permissions. See the [hook contract](../reference/claude-hooks.md).

## Try the hooks for one run

If you don't want persistent hooks yet, you can inject temporary `PreToolUse`, `PostToolUse`, `PreCompact`, and `PostCompact` settings through Claude Code's `--settings` flag for a single session.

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

Copy the `hc-hooks show` ID from any compacted result and run it from the same workspace.

Recover the full original output:

```sh
hc-hooks show 0123456789abcdef0123456789abcdef
```

Fetch only a 1-based inclusive line range:

```sh
hc-hooks show 0123456789abcdef0123456789abcdef --lines 2:41
```

Or inspect the saved artifact without dumping everything using `facts`, `search`, or `around`:

```sh
hc-hooks search 0123456789abcdef0123456789abcdef "FAILED"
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
