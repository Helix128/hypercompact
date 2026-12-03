![Hypercompact with its mint HC monogram and a pattern of text lines shrinking from left to right](docs/assets/hc-hero.png)

**Hypercompact** cuts token waste for AI coding agents (**Claude Code**, **Codex CLI** and **Antigravity**) without throwing information away.

Test runs, build logs, search hits and web pages are mostly noise. Hypercompact folds that noise before the model pays to read it, and saves the exact original on disk. If the agent needs a skipped line later, it asks for just that range. Skills load the same way: only the sections a task needs, through the CLI and MCP.

[Install](#install-and-launch) · [See an example](#example) · [Benchmarks](#benchmarks) · [Documentation](#documentation)

<h2 id="install-and-launch"><img alt="Install and launch" src="docs/assets/headings/h2-install-and-launch.svg" height="44"></h2>

Install the prebuilt binaries from [GitHub Releases](https://github.com/Helix128/hypercompact/releases) and turn on the hooks. No Go toolchain needed.

```sh
curl -fsSL https://raw.githubusercontent.com/Helix128/hypercompact/main/scripts/install-release.sh | sh
hypercomp install
```

Add `$HOME/.local/bin` to your `PATH` if it isn't there yet, then open `claude`, `codex` or Antigravity as usual.

| To do this | Run |
| --- | --- |
| Configure a single client | `hypercomp install claude`, `codex` or `agy` |
| Install for one repository only | `hypercomp install --scope project` |
| Measure without compacting | `hypercomp install --mode observe` |
| Update to the latest release | `hypercomp update` |

To build from source instead, you need Go 1.24 or later:

```sh
git clone https://github.com/Helix128/hypercompact.git
cd hypercompact && ./install.sh
```

> **Next:** [Hook setup and commands](docs/reference/hooks-cli.md) · [Claude Code](docs/guides/claude.md) · [Codex CLI](docs/guides/codex.md)

---

<h2 id="example"><img alt="Example" src="docs/assets/headings/h2-example.svg" height="44"></h2>

Say `pytest -v` prints 250 passing tests before one failure.

**Before**, what the tool prints:

```text
tests/test_calc.py::test_regular_000 PASSED
tests/test_calc.py::test_regular_001 PASSED
... (247 more passing lines) ...
tests/test_calc.py::test_regular_249 PASSED
FAILED tests/test_calc.py::test_vip_discount_exact - AssertionError: expected 80 got 100
```

**After**, what your agent sees:

```text
tests/test_calc.py::test_regular_000 PASSED
[hypercompact: omitted 248 passing test lines (original lines 2-249); recover: hc-hooks show 0123456789abcdef0123456789abcdef --lines 2:249]
tests/test_calc.py::test_regular_249 PASSED
FAILED tests/test_calc.py::test_vip_discount_exact - AssertionError: expected 80 got 100
```

The failure stays intact. Only the passing noise is folded.

<h3 id="how-recovery-works"><img alt="How recovery works" src="docs/assets/headings/h3-how-recovery-works.svg" height="32"></h3>

You never have to memorize or type the hash. The `hc-hooks show <id> --lines A:B` pointer sits inside the output the model reads, so on a later turn the agent can fetch just the omitted range—or inspect it progressively with `hc-hooks facts`, `search`, `around`, and the opt-in read-only MCP evidence tool—instead of re-running the whole suite.

To see how much was compacted and how many bytes it saved, run `hypercomp hooks stats`.

<h3 id="what-gets-compacted"><img alt="What gets compacted" src="docs/assets/headings/h3-what-gets-compacted.svg" height="32"></h3>

| Folded | Left untouched |
| --- | --- |
| Repetitive build logs | Non-test failures |
| Passing tests, even inside a failing suite (every failure and stack trace stays) | Diffs |
| Search results | File readers such as `cat` and `sed` |
| JSON and web output | Raw-output flags (`--nocapture`, `--verbose`) and interactive commands |

A folded view must save at least 512 bytes and 20%, or the original goes through as is. [Compaction pipeline](docs/architecture/compaction-pipeline.md)

---

<h2 id="benchmarks"><img alt="Benchmarks" src="docs/assets/headings/h2-benchmarks.svg" height="44"></h2>

| Test | Result |
| --- | --- |
| Local recovery | Compacted tool output shrank by **63.86%**, and every original came back exactly |
| Single commands, Claude | 8/8 tasks passed, with **21.1% fewer input tokens** on Opus 5.5 and **21.5% fewer** on Sonnet 5.5 |
| Long sessions, Sonnet 5.5 (4–6 turns) | Estimated API cost down **40.7%** (`$0.1980` hooks + skill vs. `$0.3339` native) and **29.4%** below Caveman full |
| 6-turn multi-tool triage | Cost down by up to **53.6%** |

[Results and trade-offs](docs/benchmarks/results.md)

![Matched tool-output comparisons with task passes, input tokens and estimated API cost.](docs/assets/benchmark-tools.png)

---

<h2 id="optional-response-skill"><img alt="Optional response skill" src="docs/assets/headings/h2-optional-response-skill.svg" height="44"></h2>

The [Hypercompact skill](skills/hypercompact/SKILL.md) works on the other side of the conversation. The hooks shorten what the model reads, and the skill keeps what it writes concise and complete.

In matched skill evaluations it passed 8/8 on both models, with **60.5% fewer output tokens** than native on Opus 5.5 and **38.6% fewer** on Sonnet 5.5. Combined with the hooks, it gave the lowest cost on 6-turn multi-tool triage. It uses model-specific prompting guidance when it knows the model, and a general approach otherwise. [Skill results](docs/benchmarks/results.md#response-skills)

To enable it in a project, copy `skills/hypercompact` into `.agents/skills/` for Codex or `.claude/skills/` for Claude Code. Start a new session and ask the agent to use the Hypercompact skill.

---

<h2 id="optional-launch-modes"><img alt="Optional launch modes" src="docs/assets/headings/h2-optional-launch-modes.svg" height="44"></h2>

- **Claude hooks for one run.** `hypercomp claude --mode compact` supplies temporary hook settings. Use `--mode observe` to collect counters while Claude receives the original output. [Claude Code guide](docs/guides/claude.md#try-the-hooks-for-one-run)
- **Codex API relay.** `hypercomp codex --profile api --mode compact -- exec "Run the tests"` starts a local Responses API relay for an API-key session. It measures provider usage and can compact eligible Cargo output. [Relay reference](docs/reference/proxy.md)
- **Opt-in cost-aware router (`--router` / `HC_ROUTER=1`).** Evaluates versioned `codec/v1/*` representations with protected-invariant verification, cost/risk selection, and anchored compaction checkpoints (off by default). [Context router & adoption status](docs/architecture/context-router.md)

---

<h2 id="documentation"><img alt="Documentation" src="docs/assets/headings/h2-documentation.svg" height="44"></h2>

| Layer | Purpose | Start with |
| --- | --- | --- |
| **Guides** | Everyday setup and usage | [Claude Code](docs/guides/claude.md) · [Codex CLI](docs/guides/codex.md) |
| **Reference** | Exact shipped CLI, hook, and relay contracts | [Hooks CLI](docs/reference/hooks-cli.md) · [Relay reference](docs/reference/proxy.md) |
| **Architecture** | System boundaries, pipeline, and router status | [Architecture](ARCHITECTURE.md) · [Pipeline](docs/architecture/compaction-pipeline.md) · [Context router](docs/architecture/context-router.md) |
| **Benchmarks** | Empirical results and evaluation protocol | [Benchmarks](docs/benchmarks/results.md) · [Evaluation](docs/benchmarks/evaluation.md) |
| **Research** | Representation routing and cache research | [Documentation map](docs/README.md) · [Context routing](docs/research/context-routing.md) |

[Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [GPL 3.0](LICENSE)
