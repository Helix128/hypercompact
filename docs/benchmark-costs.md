# Benchmarks

This suite measures two jobs on Claude Opus 5.5 and Claude Sonnet 5.5: tool-output hooks that shorten what the assistant reads from a command, and response skills that change how the assistant writes. It also tests both together across multi-turn sessions. Each test includes the unmodified client as a baseline.

| Suite | Setups compared |
| --- | --- |
| Single-command tool output | Native client, Hypercompact hooks, Caveman's native shrink hook, Hypercompact hooks + skill |
| Response skills | Native client, Hypercompact skill, Caveman skill at its default intensity |
| Long multi-turn sessions (4–6 turns) | Native client, Hypercompact hooks, Caveman shrink hook, Hypercompact hooks + skill, Caveman hooks + skill |

## How to read the results

The single-command tool and skill suites run four tasks twice on Claude Opus 5.5 and Claude Sonnet 5.5, at low effort, in a seeded order. Within each model and repeat the setups get the same task and test data.

For the single-command tool tests, an assistant runs a fixture command once (Cargo progress, a passing suite, literal diagnostics, or JSON) and reports a verification code. The Caveman runs load its shrink hook and engine, and a saved rewrite flag confirms when the hook offered a replacement command.

The skill tests use an incident update, a developer diagnosis, an operator handoff, and a JSON reply. They check key details and strict JSON format. Both skill bodies are supplied as instructions and these runs do not test client discovery.

The long multi-turn suite runs four 4–6 turn scenarios on Claude Sonnet 5.5 using `--resume`: `debug-fix-retest` (failing pytest -> edit `calc.py` -> retest -> JSON), `omitted-line-recovery` (21 KB Cargo log -> follow-ups -> recover line 210), `multi-tool-triage` (`cargo` + `rg` + JSON report -> synthesis -> JSON), and `non-regression-control` (`git diff` + failing check + short check -> JSON).

Token prices are standard Claude API equivalents as of December 2, 2026. These runs used existing sign-ins and cache warmth varied. Compare success before cost. Each table gives totals across attempts. [Pricing calculator](../tests/benchmark_costs.py) · [Claude pricing](https://platform.claude.com/docs/en/about-claude/pricing)

## Tool-output compaction

![Matched tools comparisons with task passes, tokens and estimated API cost.](assets/benchmark-tools.png)

### Claude Opus 5.5

| Setup | Passed | Input tokens | Output tokens | Estimated API USD |
| --- | ---: | ---: | ---: | ---: |
| Native | 8/8 | 110,641 | 1,463 | $0.319853 |
| Hypercompact hooks | 8/8 | 87,318 | 2,107 | $0.178987 |
| Caveman shrink hook | 8/8 | 80,229 | 1,537 | $0.105665 |
| Hypercompact hooks + skill | 8/8 | 94,655 | 1,870 | $0.206798 |

[Per-attempt data](benchmarks/tools-opus.jsonl)

### Claude Sonnet 5.5

| Setup | Passed | Input tokens | Output tokens | Estimated API USD |
| --- | ---: | ---: | ---: | ---: |
| Native | 8/8 | 109,568 | 1,174 | $0.153782 |
| Hypercompact hooks | 8/8 | 86,036 | 1,437 | $0.078699 |
| Caveman shrink hook | 8/8 | 78,920 | 1,280 | $0.049901 |
| Hypercompact hooks + skill | 8/8 | 93,569 | 1,317 | $0.097901 |

[Per-attempt data](benchmarks/tools-sonnet.jsonl)

## Response skills

![Matched skills comparisons with task passes, tokens and estimated API cost.](assets/benchmark-skills.png)

### Claude Opus 5.5

| Setup | Passed | Input tokens | Output tokens | Estimated API USD |
| --- | ---: | ---: | ---: | ---: |
| Native | 8/8 | 24,818 | 3,420 | $0.106286 |
| Hypercompact skill | 8/8 | 28,170 | 1,351 | $0.068774 |
| Caveman skill | 7/8 | 43,658 | 2,522 | $0.110393 |

[Per-attempt data](benchmarks/skills-opus.jsonl)

### Claude Sonnet 5.5

| Setup | Passed | Input tokens | Output tokens | Estimated API USD |
| --- | ---: | ---: | ---: | ---: |
| Native | 8/8 | 24,242 | 2,879 | $0.047441 |
| Hypercompact skill | 8/8 | 27,594 | 1,768 | $0.038266 |
| Caveman skill | 7/8 | 43,082 | 2,126 | $0.050945 |

[Per-attempt data](benchmarks/skills-sonnet.jsonl)

## Long multi-turn sessions

![Long multi-turn sessions on Claude Sonnet 5.5 showing input tokens and estimated API cost.](assets/benchmark-long.png)

### Claude Sonnet 5.5 totals (4 scenarios, 4–6 turns each)

| Setup | Passed | Input tokens | Output tokens | Estimated API USD | Tool calls |
| --- | ---: | ---: | ---: | ---: | ---: |
| Native | 4/4 | 694,269 | 3,061 | $0.333923 | 8 |
| Hypercompact hooks | 4/4 | 561,448 | 3,468 | $0.223916 | 8 |
| Caveman shrink hook | 4/4 | 583,964 | 3,173 | $0.243587 | 8 |
| Hypercompact hooks + skill | 4/4 | 573,763 | 2,501 | $0.220017 | 8 |
| Caveman hooks + skill | 4/4 | 650,980 | 2,673 | $0.280279 | 8 |

### Estimated API USD by scenario

| Scenario | Native | Hypercompact hooks | Caveman shrink hook | Hypercompact hooks + skill | Caveman hooks + skill |
| --- | ---: | ---: | ---: | ---: | ---: |
| `debug-fix-retest` (4 turns) | $0.098614 | $0.080339 | **$0.056216** | $0.075143 | $0.065846 |
| `omitted-line-recovery` (5 turns) | $0.073327 | **$0.044171** | $0.045631 | $0.046288 | $0.054104 |
| `multi-tool-triage` (6 turns) | $0.121046 | $0.057348 | $0.100505 | **$0.056170** | $0.109511 |
| `non-regression-control` (4 turns) | **$0.040936** | $0.042058 | $0.041235 | $0.042416 | $0.050818 |

[Per-attempt data](benchmarks/long-sonnet.jsonl)

## Local recovery

The local suite feeds synthetic tool events to the Claude and Codex hooks and verifies that compacted output can be recovered byte for byte. Controls check that short output and failures are preserved, while noisy failing test suites fold passing lines without hiding errors. Across 31 test rows (27 compacted, 4 untouched controls), compacted output shrank by **63.86%** (`221,952` to `80,211` bytes) with **100%** exact recovery and **9.13 ms** median latency. This suite makes zero model calls. [Local results](benchmarks/hooks-local.json)

## Where each approach wins

- **Multi-tool long sessions and overall session cost (Hypercompact):** In the 4-scenario Sonnet 5.5 suite, Hypercompact cut total estimated cost by **34.1%** (`$0.2200` hooks + skill / `$0.2239` hooks vs. `$0.3339` native), outperforming Caveman (`$0.2436` hooks / `$0.2803` hooks + skill) and emitting the fewest output tokens overall (`2,501` vs. `2,673` for `caveman-full`). The widest gap appeared in `multi-tool-triage` (`$0.0562` vs. `$0.1005`), where Hypercompact compacted `cargo`, `rg`, and large JSON outputs together (`35,556` to `3,102` bytes) and amortized its concise skill prompt across 6 turns.
- **Standalone response skills (Hypercompact):** Hypercompact's skill passed **8/8** on both Opus 5.5 and Sonnet 5.5 (vs. **7/8** for Caveman's skill), cut output tokens by **60.5%** on Opus and **38.6%** on Sonnet vs. native, and kept total cost below native on both models because its shorter instructions added far less input-token overhead.
- **Lossless recovery and strict controls (Hypercompact):** In `omitted-line-recovery`, Hypercompact shrank a 21.7 KB log to 641 bytes and recovered line 210 via `hc-hooks show` without re-running `cargo`, while leaving `git diff`, short failures, and short outputs untouched in `non-regression-control`.
- **Single-command fixtures and failing-test debugging (Caveman):** Caveman's shrink hook achieved lower cost on single-command Claude benchmarks (`$0.1057` vs. `$0.1790` on Opus; `$0.0499` vs. `$0.0787` on Sonnet) and in `debug-fix-retest` (`$0.0562` vs. `$0.0751` hooks + skill). On Claude Code, `PreToolUse` command rewrites apply before execution regardless of exit code, whereas `PostToolUse` hooks only run when a command exits `0` (failing commands fire `PostToolUseFailure`), so Caveman's `shrink` wrapper compressed Turn 1's failing `pytest -v` output while Hypercompact's `PostToolUse` hook only saw Turn 2's passing run.

## Reproduce

Run from the repository root with the tested Hypercompact build, signed-in Claude Code client, and Caveman CLI and engine available on PATH.

```sh
python3 tests/hooks_bench.py /path/to/hc-hooks
python3 tests/claude_caveman_eval.py --run-live --model claude-opus-5-5 \
  --repetitions 2 --arms native hypercompact caveman-hooks hooks-and-skill \
  --caveman-hook-command "$PWD/tests/caveman_shrink_hook.sh"
python3 tests/response_skills_eval.py claude claude-opus-5-5 /path/to/caveman/SKILL.md
python3 tests/long_session_eval.py --run-live --client claude --model claude-sonnet-5-5 \
  --caveman-skill /path/to/caveman/SKILL.md \
  --caveman-hook-command "$PWD/tests/caveman_shrink_hook.sh" \
  --out /tmp/long-claude-sonnet-5-5.jsonl
python3 tests/benchmark_costs.py
python3 tests/plot_benchmark_costs.py
```

Use `claude-sonnet-5-5` in the single-command or skill commands to reproduce the Sonnet trials. The live commands consume subscription usage. The final command needs Matplotlib.
