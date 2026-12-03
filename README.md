![Hypercompact with its mint HC monogram and a pattern of text lines shrinking from left to right](docs/assets/hc-hero.png)

**Hypercompact** cuts token waste for **Claude Code**, **Codex CLI**, and **Antigravity** without throwing information away.

Test runs, build logs, search hits, and web pages are mostly noise. Hypercompact folds that noise before the model pays to read it and saves the exact original on disk. When the agent needs something that was skipped, it asks for just that slice. Skills load the same way: only the sections a task needs, through the CLI and MCP.

[Install](#install-and-launch) · [See an example](#example) · [Benchmarks](#benchmarks) · [Documentation](#documentation)

<h2 id="install-and-launch"><img alt="Install and launch" src="docs/assets/headings/h2-install-and-launch.svg" height="44"></h2>

Install the prebuilt binaries from [GitHub Releases](https://github.com/Helix128/hypercompact/releases) and register the hooks:

```sh
curl -fsSL https://raw.githubusercontent.com/Helix128/hypercompact/main/scripts/install-release.sh | sh
hypercomp install
```

Add `$HOME/.local/bin` to your `PATH` if it isn't there yet, then open `claude`, `codex`, or Antigravity as usual.

If you only want one client configured, pass `claude`, `codex`, or `agy` to `hypercomp install`. Add `--scope project` to write hooks only into the current repository, or `--mode observe` to measure savings without changing what the agent sees. Later, `hypercomp update` pulls the latest release.

To build from source instead, you need Go 1.24 or later:

```sh
git clone https://github.com/Helix128/hypercompact.git
cd hypercompact && ./install.sh
```

For client-specific details, see the [Claude Code guide](docs/guides/claude.md), the [Codex CLI guide](docs/guides/codex.md), and the [Hooks CLI reference](docs/reference/hooks-cli.md).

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

You never have to memorize or type the hash. The `hc-hooks show <id> --lines A:B` pointer sits right inside the output the model reads. On a later turn, the agent can fetch that exact range, or inspect the saved artifact progressively with `hc-hooks facts`, `search`, `around`, and the opt-in read-only MCP evidence tool instead of re-running the suite.

To see how much was compacted and how many bytes it saved, run `hypercomp hooks stats`.

<h3 id="what-gets-compacted"><img alt="What gets compacted" src="docs/assets/headings/h3-what-gets-compacted.svg" height="32"></h3>

Hypercompact folds repetitive build logs, passing test runs (even inside a failing suite, while keeping every failure and stack trace), search results, JSON payloads, and web navigation boilerplate.

It leaves non-test failures, diffs, file readers such as `cat` and `sed`, raw-output flags (`--nocapture`, `--verbose`), and interactive commands untouched. A folded view also has to save at least 512 bytes and 20%, otherwise the original goes through unchanged. See the [compaction pipeline](docs/architecture/compaction-pipeline.md) for the exact rules.

<h2 id="benchmarks"><img alt="Benchmarks" src="docs/assets/headings/h2-benchmarks.svg" height="44"></h2>

In local recovery checks, compacted tool output shrank by **63.86%** and every original came back byte for byte. On single-command Claude evaluations, all setups passed 8/8 tasks with **21.1% fewer input tokens** on Opus 5.5 and **21.5% fewer** on Sonnet 5.5. Across 4–6 turn Sonnet 5.5 sessions, estimated API cost dropped **40.7%** (`$0.1980` with hooks and skill vs. `$0.3339` native, and **29.4%** below Caveman full), reaching up to **53.6%** lower cost on 6-turn multi-tool triage.

See [results and trade-offs](docs/benchmarks/results.md) for per-attempt traces and methodology.

![Matched tool-output comparisons with task passes, input tokens and estimated API cost.](docs/assets/benchmark-tools.png)

<h2 id="optional-response-skill"><img alt="Optional response skill" src="docs/assets/headings/h2-optional-response-skill.svg" height="44"></h2>

The [Hypercompact skill](skills/hypercompact/SKILL.md) works on the other side of the conversation. The hooks shorten what the model reads, and the skill keeps what it writes concise and complete.

In matched skill evaluations it passed 8/8 on both models, with **60.5% fewer output tokens** than native on Opus 5.5 and **38.6% fewer** on Sonnet 5.5. Combined with the hooks, it gave the lowest cost on 6-turn multi-tool triage. It uses model-specific prompting guidance when it knows the model, and a general approach otherwise. More details in [skill results](docs/benchmarks/results.md#response-skills).

To enable it in a project, copy `skills/hypercompact` into `.agents/skills/` for Codex or `.claude/skills/` for Claude Code. Start a new session and ask the agent to use the Hypercompact skill.

<h2 id="optional-launch-modes"><img alt="Optional launch modes" src="docs/assets/headings/h2-optional-launch-modes.svg" height="44"></h2>

You can test Claude hooks for a single session with `hypercomp claude --mode compact` (or `--mode observe` to collect counters while Claude sees the original output); see the [Claude Code guide](docs/guides/claude.md#try-the-hooks-for-one-run).

For API-key Codex sessions, `hypercomp codex --profile api --mode compact -- exec "Run the tests"` starts a loopback Responses API relay that records provider usage and compacts eligible Cargo output. Details live in the [relay reference](docs/reference/proxy.md).

Both `hc-hooks` and `hc-proxy` also support an opt-in cost-aware router (`--router` or `HC_ROUTER=1`, off by default) that scores versioned `codec/v1/*` representations against protected-invariant checks and anchored compaction checkpoints. See [context router status](docs/architecture/context-router.md).

<h2 id="documentation"><img alt="Documentation" src="docs/assets/headings/h2-documentation.svg" height="44"></h2>

The full documentation map is in [docs/README.md](docs/README.md). Start with the [Claude](docs/guides/claude.md) or [Codex](docs/guides/codex.md) guides for setup, the [Hooks CLI](docs/reference/hooks-cli.md) and [relay](docs/reference/proxy.md) references for flags and commands, [Architecture](ARCHITECTURE.md), the [compaction pipeline](docs/architecture/compaction-pipeline.md), and [context router status](docs/architecture/context-router.md) for system design, [benchmarks](docs/benchmarks/results.md) and [evaluation](docs/benchmarks/evaluation.md) for measurements, or [context routing](docs/research/context-routing.md) for experimental notes.

[Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [GPL 3.0](LICENSE)
