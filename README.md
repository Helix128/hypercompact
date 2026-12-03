![Hypercompact with its mint HC monogram and a pattern of text lines shrinking from left to right](docs/assets/hc-hero.png)

**Hypercompact** cuts token waste for AI coding agents (**Claude Code**, **Codex CLI**, and **Antigravity**) without throwing away information. It folds noisy test runs, build logs, search hits, and web output before the model pays to read them—saving the exact original on disk so the agent can pull back any omitted line on demand—and loads only the specific skill sections needed for the current task via CLI and MCP.

[Install](#install-and-launch) · [See an example](#example) · [Benchmarks](#benchmarks) · [Documentation](#documentation)

<h2 id="install-and-launch"><img alt="Install and launch" src="docs/assets/headings/h2-install-and-launch.svg" height="44"></h2>

Install prebuilt binaries from [GitHub Releases](https://github.com/Helix128/hypercompact/releases) and enable hooks for **Claude Code**, **Codex CLI**, and **Antigravity** in two commands (no Go required):

```sh
curl -fsSL https://raw.githubusercontent.com/Helix128/hypercompact/main/scripts/install-release.sh | sh
hypercomp install
```

Add `$HOME/.local/bin` to `PATH` if needed, then open `claude`, `codex`, or Antigravity as usual. Pass a client name (`hypercomp install claude|codex|agy`) to configure one client, `--scope project` for a single repo, or `--mode observe` to measure without compacting. Run `hypercomp update` anytime to update to the latest release. To build from source instead (Go 1.24+): `git clone https://github.com/Helix128/hypercompact.git && cd hypercompact && ./install.sh`. [Hook setup and commands](docs/hooks-cli.md) · [Claude Code](docs/claude-usage.md) · [Codex CLI](docs/codex-usage.md)

<h2 id="example"><img alt="Example" src="docs/assets/headings/h2-example.svg" height="44"></h2>

Suppose `pytest -v` prints 250 passing tests before 1 failure.

**Before** (what the tool prints):

```text
tests/test_calc.py::test_regular_000 PASSED
tests/test_calc.py::test_regular_001 PASSED
... (247 more passing lines) ...
tests/test_calc.py::test_regular_249 PASSED
FAILED tests/test_calc.py::test_vip_discount_exact - AssertionError: expected 80 got 100
```

**After** (what your agent sees):

```text
tests/test_calc.py::test_regular_000 PASSED
[hypercompact: omitted 248 passing test lines (original lines 2-249); recover: hc-hooks show 0123456789abcdef0123456789abcdef --lines 2:249]
tests/test_calc.py::test_regular_249 PASSED
FAILED tests/test_calc.py::test_vip_discount_exact - AssertionError: expected 80 got 100
```

<h3 id="how-recovery-works"><img alt="How recovery works" src="docs/assets/headings/h3-how-recovery-works.svg" height="32"></h3>

You never have to memorize or type the hash. Hypercompact saves the exact original output on disk and puts that `hc-hooks show <id> --lines A:B` pointer directly inside the output the model reads. If the agent ever needs an omitted line on a later turn, it calls `hc-hooks show` for just that range instead of re-running the entire test suite.

Run `hypercomp status` or `hypercomp hooks stats` to see how many tool outputs were compacted and how many bytes were saved.

<h3 id="what-gets-compacted"><img alt="What gets compacted" src="docs/assets/headings/h3-what-gets-compacted.svg" height="32"></h3>

The hooks shorten repetitive build logs, passing test runs (even inside a failing test suite, while keeping every failure and stack trace intact), search results, JSON, and web output. A view must save at least 512 bytes and 20%. Non-test failures, diffs, file readers such as `cat` and `sed`, raw-output flags (`--nocapture`, `--verbose`), and interactive commands keep their original output. [Compaction pipeline](docs/compaction-pipeline.md)

<h2 id="benchmarks"><img alt="Benchmarks" src="docs/assets/headings/h2-benchmarks.svg" height="44"></h2>

In local tests, Hypercompact reduced compacted tool output by **63.86%** and recovered every original exactly. In single-command Claude comparisons, all tasks passed (`8/8`) and Hypercompact used **21.1% fewer input tokens** with Opus 5.5 and **21.5% fewer** with Sonnet 5.5. In 4–6 turn long sessions on Sonnet 5.5, Hypercompact cut total estimated API cost by **40.7%** (`$0.1980` hooks + skill vs. `$0.3339` native, and **29.4% less** than Caveman full) and up to **53.6%** on 6-turn multi-tool triage. [See the results and trade-offs](docs/benchmark-costs.md).

![Matched tool-output comparisons with task passes, input tokens and estimated API cost.](docs/assets/benchmark-tools.png)

<h2 id="optional-response-skill"><img alt="Optional response skill" src="docs/assets/headings/h2-optional-response-skill.svg" height="44"></h2>

The [Hypercompact skill](skills/hypercompact/SKILL.md) guides concise, complete responses and complements the tool-output hooks. In matched skill evaluations, it passed **8/8** on Opus 5.5 (**60.5% fewer output tokens** vs native) and Sonnet 5.5 (**38.6% fewer**), and combining hooks + skill achieved the lowest cost on 6-turn multi-tool triage. [See the response skill results](docs/benchmark-costs.md#response-skills). It uses model-specific prompting guidance when the model is known and a general approach otherwise.

To make the skill available in a project, copy `skills/hypercompact` into `.agents/skills/` for Codex or `.claude/skills/` for Claude Code. Start a new agent session and ask it to use the Hypercompact skill. [Skill installation](https://developers.openai.com/api/reference/cli)

<h2 id="optional-launch-modes"><img alt="Optional launch modes" src="docs/assets/headings/h2-optional-launch-modes.svg" height="44"></h2>

- **Claude hooks for one run.** `hypercomp claude --mode compact` supplies temporary hook settings. Use `--mode observe` to collect counters while Claude receives the original output. [Claude Code guide](docs/claude-usage.md#try-the-hooks-for-one-run)
- **Codex API relay.** `hypercomp codex --profile api --mode compact -- exec "Run the tests"` starts a local Responses API relay for an API-key session. The relay measures provider usage and can compact eligible Cargo output. [Relay reference](docs/proxy.md)

<h2 id="documentation"><img alt="Documentation" src="docs/assets/headings/h2-documentation.svg" height="44"></h2>

- [Hooks and plugins](docs/hooks-cli.md) for setup, recovery, and local state.
- [Architecture](ARCHITECTURE.md) and the [compaction pipeline](docs/compaction-pipeline.md) for how tool results move through Hypercompact.
- [Benchmarks](docs/benchmark-costs.md) for results, examples and cost estimates. [Evaluation](docs/compaction-evaluation.md) covers future testing and related research.
- [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [GPL 3.0](LICENSE)
