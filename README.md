![Hypercompact with its mint HC monogram and a pattern of text lines shrinking from left to right](docs/assets/hc-hero.png)

# Hypercompact

**Hypercompact** shortens repetitive tool output for Claude Code, Codex CLI, Antigravity, and OpenCode. Your agent can recover the original lines from disk with `hypercomp show`, even after the code has changed.

Part of [HyperAI](#hyperai). Use Hypercompact on its own or pair it with [Hypercoop](https://github.com/Helix128/hypercoop) for task planning and review.

[Install](#install-and-launch) · [Example](#example) · [Alternatives](docs/alternatives.md) · [Documentation](docs/README.md)

<h2 id="install-and-launch"><img alt="Install and launch" src="docs/assets/headings/h2-install-and-launch.svg" height="44"></h2>

[Releases](https://github.com/Helix128/hypercompact/releases) support Linux and [Windows](docs/guides/setup.md#windows) on x64 and ARM64. On Linux, the installer puts `hypercomp` in `~/.local/bin` and registers hooks for installed clients. For a single client or a single repository, follow the [setup guide](docs/guides/setup.md) first.

```sh
curl -fsSL https://raw.githubusercontent.com/Helix128/hypercompact/main/scripts/install-release.sh | sh
export PATH="$HOME/.local/bin:$PATH"
hypercomp hooks status
```

Start a new client session and review any hook prompts. Compaction runs locally by default. Saved output may contain sensitive data. See [storage and security](SECURITY.md) before using it on private logs.

<h2 id="example"><img alt="Example" src="docs/assets/headings/h2-example.svg" height="44"></h2>

A test suite prints 250 passes and one failure. Here is an illustrative view of the same run.

**Original output**

```text
tests/test_calc.py::test_regular_000 PASSED
tests/test_calc.py::test_regular_001 PASSED
... (247 more passing lines) ...
tests/test_calc.py::test_regular_249 PASSED
FAILED tests/test_calc.py::test_vip_discount_exact - AssertionError: expected 80 got 100
```

**What the agent sees**

```text
tests/test_calc.py::test_regular_000 PASSED
[hypercompact: omitted 248 passing test lines (original lines 2-249); recover: hypercomp show 0123456789ab --lines 2:249]
tests/test_calc.py::test_regular_249 PASSED
FAILED tests/test_calc.py::test_vip_discount_exact - AssertionError: expected 80 got 100
```


The agent can inspect the omitted lines using the ID in the result. If the source changes between turns, the saved output still describes the original run.

```sh
hypercomp show 0123456789ab --lines 2:249
hypercomp hooks stats
```

<h2 id="benchmarks"><img alt="Benchmarks" src="docs/assets/headings/h2-benchmarks.svg" height="44"></h2>

In the local recovery benchmark, 27 Claude Code and Codex fixtures went from **221,953 to 55,534 bytes** combined (74.98% smaller). The pre-integration build from `b869f3e` returned 79,260 bytes (64.29% smaller). Both builds recovered all 27 originals exactly and left four controls untouched. [Fixture results and reproduction](docs/benchmarks/results.md#local-native-hook-comparison)

This test used five iterations per case and made no model calls. It measures tool output size. Earlier live evaluations used different builds and small samples to measure task success and estimate costs. [Earlier live evaluations](docs/benchmarks/results.md#live-v017-vs-v020-comparison-december-3-2026)

## HyperAI

[Hypercoop](https://github.com/Helix128/hypercoop) connects a change to its acceptance criteria, worktree, and review. Hypercompact keeps the test output available. When a reviewer needs a particular failure, share the relevant lines or a recovery reference they can access in the same workspace.

<h2 id="documentation"><img alt="Documentation" src="docs/assets/headings/h2-documentation.svg" height="44"></h2>

- [Setup and updates](docs/guides/setup.md) · [Claude Code](docs/guides/claude.md) · [Codex CLI](docs/guides/codex.md) · [Antigravity](docs/guides/setup.md#antigravity) · [OpenCode](docs/guides/opencode.md)
- [How recovery works](docs/guides/setup.md#how-recovery-works) · [Hooks CLI](docs/reference/hooks-cli.md) · [All documentation](docs/README.md)

[Contributing](CONTRIBUTING.md) · [GPL-3.0](LICENSE)
