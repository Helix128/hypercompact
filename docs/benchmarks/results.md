# Benchmarks

These benchmarks test two separate parts of Hypercompact on Claude Opus 5.5 and Claude Sonnet 5.5: **tool-output hooks** (which shorten what the model reads from a command) and **response skills** (which keep what it writes concise), plus a multi-turn suite that combines both. Every suite compares against the unmodified native client on the exact same tasks, fixtures, and seeded order.

> [!NOTE]
> **Currency:** The local recovery suite ([hooks-local.json](hooks-local.json)) and 7-arm local matrix ([router-local-matrix.json](router-local-matrix.json)) were refreshed on the `v0.2.0` codebase (zero paid API calls). The live Claude Opus 5.5 and Sonnet 5.5 runs below are from December 2, 2026 (`v0.1.x` hooks); live paid runs for `--router` and the `artifact_evidence` MCP tool remain gated until separately authorized.

## How to read the results

Token prices use standard Claude API equivalents as of December 2, 2026 ([pricing calculator](../../tests/benchmark_costs.py) · [Claude pricing](https://platform.claude.com/docs/en/about-claude/pricing)). Live runs used existing sign-ins where cache warmth varied, so compare task pass rate first and estimated cost second.

- **Single-command tool output:** Four tasks run twice on each model (Cargo progress, a passing suite, literal diagnostics, and JSON). The Caveman runs load its shrink hook and engine, and a saved rewrite flag confirms when the hook offered a replacement command.
- **Response skills:** Four tasks (an incident update, a developer diagnosis, an operator handoff, and a strict JSON reply) checked for key details and exact JSON formatting. Skill bodies are supplied directly as instructions, so these runs do not test client discovery.
- **Long multi-turn sessions:** Four 4–6 turn scenarios on Claude Sonnet 5.5 with `--resume`: `debug-fix-retest` (failing pytest, edit `calc.py`, retest, JSON), `omitted-line-recovery` (21 KB Cargo log, follow-ups, recover line 210), `multi-tool-triage` (`cargo` + `rg` + JSON report, synthesis, JSON), and `non-regression-control` (`git diff` + failing check + short check, JSON).

## Tool-output compaction

![Matched tools comparisons with task passes, tokens and estimated API cost.](../assets/benchmark-tools.png)

### Claude Opus 5.5

| Setup | Passed | Input tokens | Output tokens | Estimated API USD |
| --- | ---: | ---: | ---: | ---: |
| Native | 8/8 | 110,641 | 1,463 | $0.319853 |
| Hypercompact hooks | 8/8 | 87,318 | 2,107 | $0.178987 |
| Caveman shrink hook | 8/8 | 80,229 | 1,537 | $0.105665 |
| Hypercompact hooks + skill | 8/8 | 94,655 | 1,870 | $0.206798 |

[Per-attempt data](tools-opus.jsonl)

### Claude Sonnet 5.5

| Setup | Passed | Input tokens | Output tokens | Estimated API USD |
| --- | ---: | ---: | ---: | ---: |
| Native | 8/8 | 109,568 | 1,174 | $0.153782 |
| Hypercompact hooks | 8/8 | 86,036 | 1,437 | $0.078699 |
| Caveman shrink hook | 8/8 | 78,920 | 1,280 | $0.049901 |
| Hypercompact hooks + skill | 8/8 | 93,569 | 1,317 | $0.097901 |

[Per-attempt data](tools-sonnet.jsonl)

## Response skills

![Matched skills comparisons with task passes, tokens and estimated API cost.](../assets/benchmark-skills.png)

### Claude Opus 5.5

| Setup | Passed | Input tokens | Output tokens | Estimated API USD |
| --- | ---: | ---: | ---: | ---: |
| Native | 8/8 | 24,818 | 3,420 | $0.106286 |
| Hypercompact skill | 8/8 | 28,170 | 1,351 | $0.068774 |
| Caveman skill | 7/8 | 43,658 | 2,522 | $0.110393 |

[Per-attempt data](skills-opus.jsonl)

### Claude Sonnet 5.5

| Setup | Passed | Input tokens | Output tokens | Estimated API USD |
| --- | ---: | ---: | ---: | ---: |
| Native | 8/8 | 24,242 | 2,879 | $0.047441 |
| Hypercompact skill | 8/8 | 27,594 | 1,768 | $0.038266 |
| Caveman skill | 7/8 | 43,082 | 2,126 | $0.050945 |

[Per-attempt data](skills-sonnet.jsonl)

## Long multi-turn sessions

![Long multi-turn sessions on Claude Sonnet 5.5 showing input tokens and estimated API cost.](../assets/benchmark-long.png)

### Claude Sonnet 5.5 totals (4 scenarios, 4–6 turns each)

| Setup | Passed | Input tokens | Output tokens | Estimated API USD | Tool calls |
| --- | ---: | ---: | ---: | ---: | ---: |
| Native | 4/4 | 694,269 | 3,061 | $0.333923 | 8 |
| Hypercompact hooks | 4/4 | 532,085 | 3,421 | $0.201399 | 8 |
| Caveman shrink hook | 4/4 | 583,964 | 3,173 | $0.243587 | 8 |
| Hypercompact hooks + skill | 4/4 | 544,466 | 2,491 | $0.197971 | 8 |
| Caveman hooks + skill | 4/4 | 650,980 | 2,673 | $0.280279 | 8 |

### Estimated API USD by scenario

| Scenario | Native | Hypercompact hooks | Caveman shrink hook | Hypercompact hooks + skill | Caveman hooks + skill |
| --- | ---: | ---: | ---: | ---: | ---: |
| `debug-fix-retest` (4 turns) | $0.098614 | $0.057822 | $0.056216 | **$0.053097** | $0.065846 |
| `omitted-line-recovery` (5 turns) | $0.073327 | **$0.044171** | $0.045631 | $0.046288 | $0.054104 |
| `multi-tool-triage` (6 turns) | $0.121046 | $0.057348 | $0.100505 | **$0.056170** | $0.109511 |
| `non-regression-control` (4 turns) | **$0.040936** | $0.042058 | $0.041235 | $0.042416 | $0.050818 |

[Per-attempt data](long-sonnet.jsonl)

## Local recovery (v0.2.0)

The local suite feeds synthetic tool events to the Claude and Codex hooks and checks that every compacted output comes back byte for byte, while keeping short outputs, diffs, and failures intact. Across 31 test rows (27 compacted, 4 untouched controls), compacted output shrank by **63.86%** (`221,952` to `80,211` bytes) with **100%** exact recovery and **9.30 ms** median latency. This suite makes zero model calls. [Local results](hooks-local.json)

## Local router and evidence matrix (v0.2.0)

Measured locally across 4 fixture scenarios (`needle-10k-cargo-test`, `compiler-diagnostics`, `gh-json`, `prose-status`; `bytes_before = 306,041`, `o200k_base` tokens, offline `gpt-5.4` rates, `paid_api_calls: false`) in [router-local-matrix.json](router-local-matrix.json):

| Arm | Success | Input tok | Cached tok | Bytes after | Est. cost (USD) | p50 (ms) | Recov. (tok) | Calls | Fact / Entity / Exact | Storage (B) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `native` | 1.00 | 105,053 | 52,526 | 306,041 | $0.144959 | 0.00 | 0 (0) | 4 | 1.00 / 1.00 / 0.75 | 0 |
| `hc-current` | 0.50 | 2,953 | 1,180 | 8,039 | $0.005238 | 17.33 | 0 (0) | 4 | 1.00 / 0.625 / 0.75 | 326,783 |
| `caveman` | 1.00 | 104,571 | 41,826 | 304,753 | $0.167829 | 0.52 | 0 (0) | 4 | 1.00 / 1.00 / 0.75 | 0 |
| `index` | 0.50 | 2,953 | 1,328 | 8,039 | $0.004905 | 17.33 | 0 (0) | 4 | 1.00 / 0.625 / 0.75 | 326,783 |
| `progressive` | 0.50 | 2,953 | 1,476 | 8,039 | $0.004572 | 17.33 | 0 (0) | 4 | 1.00 / 0.625 / 0.75 | 326,783 |
| `token-router` | 0.75 | 2,867 | 1,289 | 7,689 | $0.004777 | 17.33 | 1 (34) | 5 | 1.00 / 0.75 / 0.75 | 326,681 |
| `full-router` | 0.75 | 3,712 | 1,855 | 11,971 | $0.005616 | 17.33 | 1 (56) | 5 | 1.00 / 0.75 / 0.75 | 312,720 |

## Where each approach wins

On **long multi-turn sessions**, Hypercompact won all three noisy scenarios (`debug-fix-retest` at `$0.0531`, `omitted-line-recovery` at `$0.0442`, and `multi-tool-triage` at `$0.0562`) because folding happens deterministically before the model reads huge logs, and `hc-hooks show` recovers line 210 of a 21.7 KB log without re-running `cargo`. Total estimated cost fell **40.7%** (`$0.1980` hooks + skill vs. `$0.3339` native), beating Caveman's `$0.2436` (hooks) and `$0.2803` (hooks + skill) while writing the fewest output tokens (`2,491` vs. `2,673`).

On **standalone response skills**, Hypercompact passed **8/8** on both Opus 5.5 and Sonnet 5.5 (Caveman passed **7/8**), cutting output tokens by **60.5%** on Opus and **38.6%** on Sonnet with far less input prompt overhead. On **isolated single-command fixtures** without recovery needs, Caveman's shrink hook trimmed medium fixtures harder (`$0.1057` vs. `$0.1790` on Opus; `$0.0499` vs. `$0.0787` on Sonnet) because it discards the original instead of keeping a recoverable copy.

## Reproduce

<details>
<summary>Local and live reproduction commands (run from repo root)</summary>

Run the local hooks benchmark (zero model calls):

```sh
python3 tests/hooks_bench.py /path/to/hc-hooks
```

Run the 7-arm local matrix (zero model calls, requires `tiktoken==0.12.0`):

```sh
python3 tests/router_matrix_eval.py /path/to/hc-hooks
```

Run the single-command Claude vs. Caveman live comparison (uses subscription quota; pass `claude-sonnet-5-5` for Sonnet):

```sh
python3 tests/claude_caveman_eval.py --run-live --model claude-opus-5-5 --repetitions 2 --arms native hypercompact caveman-hooks hooks-and-skill --caveman-hook-command "$PWD/tests/caveman_shrink_hook.sh"
```

Run the standalone response-skill live comparison:

```sh
python3 tests/response_skills_eval.py claude claude-opus-5-5 /path/to/caveman/SKILL.md
```

Run the 4–6 turn live session harness:

```sh
python3 tests/long_session_eval.py --run-live --client claude --model claude-sonnet-5-5 --caveman-skill /path/to/caveman/SKILL.md --caveman-hook-command "$PWD/tests/caveman_shrink_hook.sh" --out /tmp/long-claude-sonnet-5-5.jsonl
```

Recalculate cost tables from saved JSONL files:

```sh
python3 tests/benchmark_costs.py
```

Regenerate the PNG charts (requires Matplotlib):

```sh
python3 tests/plot_benchmark_costs.py
```

</details>
