# Claude Code

Install Hypercompact's Claude Code hooks once, then start Claude Code with its normal command.

```sh
hypercomp hooks install claude
hypercomp hooks status
claude
```

Run [the installer](../README.md#install-and-launch) first if `hypercomp` is missing. The hook installer preserves your existing settings and adds Hypercompact's entries. Use `--scope project` to install them in the current project's `.claude/settings.json`, or `--mode observe` to count eligible results while keeping them literal. [Scope and commands](hooks-cli.md)

## What Claude sees

After a tool runs, the `PostToolUse` hook can replace eligible output with a shorter view. For Bash it changes the recognized stdout field and preserves stderr. The hook also handles supported search, web, and MCP output. Claude Code still runs the tools and applies its own permissions. [Hook contract](claude-reference.md)

## Try the hooks for one run

On a setup without persistent Hypercompact hooks, run one of these commands to try them for a session.

```sh
hypercomp claude --mode compact
hypercomp claude --mode observe
```

The launcher passes temporary `PostToolUse`, `PreCompact`, and `PostCompact` settings through Claude Code's `--settings` flag. Use this when testing the hook or comparing modes. Plain `hypercomp claude` opens Claude Code as usual.

## Recover output

Copy the `hc-hooks show` command from the compacted result. From the same workspace, you can also request a range of lines or inspect the hook counters.

```sh
ref=0123456789abcdef0123456789abcdef
hc-hooks show "$ref"
hc-hooks show "$ref" --lines 2:41
hypercomp hooks stats --agent claude
```

Use the reference from your actual result. Line ranges start at 1 and include both endpoints. [Local state and verification](hooks-cli.md#local-state--verification)

## Verification and measurement

Run the Claude Code smoke test against a local Messages API fixture. The test uses a temporary configuration and fixture credentials.

```sh
./install.sh /tmp/hypercompact-bin
python3 tests/claude_code_smoke.py /tmp/hypercompact-bin/hypercomp
```

The smoke test compares native output, observation mode, and compaction, then checks that recovery returns the original. For saved measurements, see the [hook benchmarks](hooks-cli.md#benchmarks) and the [Caveman pilot](caveman-benchmark.md).
