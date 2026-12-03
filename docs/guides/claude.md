# Claude Code

Install the hooks once, then start Claude Code with its normal command.

```sh
hypercomp hooks install claude
hypercomp hooks status
claude
```

If `hypercomp` is missing, run [the installer](../../README.md#install-and-launch) first. The hook installer keeps your existing settings and only adds Hypercompact's entries.

| Option | Effect |
| --- | --- |
| `--scope project` | Installs into the current project's `.claude/settings.json` |
| `--mode observe` | Counts eligible results but keeps them literal |

[Scope and commands](../reference/hooks-cli.md)

---

## What Claude sees

After a tool runs, the `PostToolUse` hook can swap eligible output for a shorter view. For Bash it changes the recognized stdout field and leaves stderr alone. The hook also handles supported search, web and MCP output. Claude Code still runs the tools and applies its own permissions. [Hook contract](../reference/claude-hooks.md)

---

## Try the hooks for one run

If you don't want persistent hooks, you can try them for a single session:

```sh
hypercomp claude --mode compact
hypercomp claude --mode observe
```

The launcher passes temporary `PreToolUse`, `PostToolUse`, `PreCompact` and `PostCompact` settings through Claude Code's `--settings` flag. It's handy for testing the hook or comparing modes. Plain `hypercomp claude` opens Claude Code as usual.

---

## Recover output

Copy the `hc-hooks show` command from the compacted result. From the same workspace you can also ask for a line range, or look at the hook counters.

```sh
ref=0123456789abcdef0123456789abcdef
hc-hooks show "$ref"
hc-hooks show "$ref" --lines 2:41
hypercomp hooks stats --agent claude
```

Use the reference from your own result. Line ranges start at 1 and include both endpoints. [Local state and verification](../reference/hooks-cli.md#local-state-and-verification)

---

## Verification and measurement

The Claude Code smoke test runs against a local Messages API fixture, with a temporary configuration and fixture credentials.

```sh
./install.sh /tmp/hypercompact-bin
python3 tests/claude_code_smoke.py /tmp/hypercompact-bin/hypercomp
```

It compares native output, observe mode and compact mode, then checks that recovery returns the original. For saved measurements, see the [benchmark results](../benchmarks/results.md).
