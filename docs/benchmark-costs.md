# Benchmarks

These benchmarks measure two jobs on Claude Opus 5.5 and Claude Sonnet 5.5: tool-output hooks, which shorten what the assistant reads from a command, and response skills, which change how it writes. A third suite tests both together across multi-turn sessions. Every test includes the unmodified client as a baseline.

| Suite | Setups compared |
| --- | --- |
| Single-command tool output | Native client, Hypercompact hooks, Caveman's native shrink hook, Hypercompact hooks + skill |
| Response skills | Native client, Hypercompact skill, Caveman skill at its default intensity |
| Long multi-turn sessions (4–6 turns) | Native client, Hypercompact hooks, Caveman shrink hook, Hypercompact hooks + skill, Caveman hooks + skill |

---

## How to read the results

Each suite runs under the same rules: every setup gets the same task and test data, in a seeded order, at low effort.

- **Single-command tool output.** Four tasks run twice on each model. The assistant runs one fixture command (Cargo progress, a passing suite, literal diagnostics or JSON) and reports a verification code. The Caveman runs load its shrink hook and engine, and a saved rewrite flag confirms when the hook offered a replacement command.
- **Response skills.** Four tasks (an incident update, a developer diagnosis, an operator handoff and a JSON reply) are checked for key details and strict JSON format. The skill bodies are supplied as instructions, so these runs don't test client discovery.
- **Long multi-turn sessions.** Four scenarios of 4–6 turns each, run on Claude Sonnet 5.5 with `--resume`:
  - `debug-fix-retest`: failing pytest, edit `calc.py`, retest, JSON.
  - `omitted-line-recovery`: 21 KB Cargo log, follow-ups, recover line 210.
  - `multi-tool-triage`: `cargo` + `rg` + JSON report, synthesis, JSON.
  - `non-regression-control`: `git diff` + failing check + short check, JSON.

> [!NOTE]
> Token prices are standard Claude API equivalents as of December 2, 2026. The runs used existing sign-ins, and cache warmth varied. Compare success first, then cost. Each table gives totals across attempts.

[Pricing calculator](../tests/benchmark_costs.py) · [Claude pricing](https://platform.claude.com/docs/en/about-claude/pricing)

---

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

---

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

---

## Long multi-turn sessions

![Long multi-turn sessions on Claude Sonnet 5.5 showing input tokens and estimated API cost.](assets/benchmark-long.png)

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

[Per-attempt data](benchmarks/long-sonnet.jsonl)

---

## Local recovery

The local suite feeds synthetic tool events to the Claude and Codex hooks and verifies that compacted output can be recovered byte for byte. Controls check that short output and failures are preserved, while noisy failing test suites fold passing lines without hiding errors. Across 31 test rows (27 compacted, 4 untouched controls), compacted output shrank by **63.86%** (`221,952` to `80,211` bytes) with **100%** exact recovery and **9.13 ms** median latency. This suite makes zero model calls. [Local results](benchmarks/hooks-local.json)

---

## Where each approach wins

| Area | Winner | Why |
| --- | --- | --- |
| Long multi-turn sessions | Hypercompact | With `PreToolUse` failing-test folding on Claude Code, it won all three noisy scenarios: `debug-fix-retest` (`$0.0531`), `omitted-line-recovery` (`$0.0442`) and `multi-tool-triage` (`$0.0562`). Total estimated cost fell **40.7%** (`$0.1980` hooks + skill, `$0.2014` hooks only, vs. `$0.3339` native), below Caveman's `$0.2436` (hooks) and `$0.2803` (hooks + skill). It also wrote the fewest output tokens: `2,491` vs. `2,673` for `caveman-full`. |
| Standalone response skills | Hypercompact | Passed **8/8** on Opus 5.5 and Sonnet 5.5 (Caveman: **7/8**). Output tokens dropped **60.5%** on Opus and **38.6%** on Sonnet vs. native. Total cost stayed under native on both, because shorter instructions add far less input overhead. |
| Lossless recovery and strict controls | Hypercompact | In `omitted-line-recovery` it shrank a 21.7 KB log to 641 bytes and recovered line 210 with `hc-hooks show`, without re-running `cargo`. In `non-regression-control` it left `git diff`, short failures and short outputs untouched. |
| Single-command tool fixtures | Caveman | On isolated one-command runs (`tools-opus` `$0.1057` vs. `$0.1790`, `tools-sonnet` `$0.0499` vs. `$0.0787`), `caveman shrink` trimmed short and medium fixtures harder, and it stores no recovery artifact. |

---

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
