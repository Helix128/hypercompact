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
| Native | 4/4 | 693,602 | 3,107 | $0.334020 | 8 |
| Hypercompact hooks | 4/4 | 560,767 | 3,285 | $0.221362 | 8 |
| Caveman shrink hook | 4/4 | 584,153 | 3,203 | $0.244074 | 8 |
| Hypercompact hooks + skill | 4/4 | 595,295 | 2,615 | $0.222241 | 8 |
| Caveman hooks + skill | 4/4 | 649,921 | 2,443 | $0.276969 | 8 |

### Estimated API USD by scenario

| Scenario | Native | Hypercompact hooks | Caveman shrink hook | Hypercompact hooks + skill | Caveman hooks + skill |
| --- | ---: | ---: | ---: | ---: | ---: |
| `debug-fix-retest` (4 turns) | $0.099345 | $0.078247 | **$0.056574** | $0.080090 | $0.063196 |
| `omitted-line-recovery` (5 turns) | $0.072944 | **$0.044458** | $0.045818 | $0.044619 | $0.053430 |
| `multi-tool-triage` (6 turns) | $0.120579 | $0.057482 | $0.100938 | **$0.055771** | $0.109364 |
| `non-regression-control` (4 turns) | $0.041153 | $0.041175 | **$0.040744** | $0.041762 | $0.050979 |

[Per-attempt data](benchmarks/long-sonnet.jsonl)

## Local recovery

The local suite feeds synthetic tool events to the Claude and Codex hooks and verifies that compacted output can be recovered byte for byte. Controls check that short output and failures are preserved. Across 31 test rows (25 compacted, 6 untouched controls), compacted output shrank by **62.51%** (`212,376` to `79,627` bytes) with **100%** exact recovery and **4.88 ms** median latency. This suite makes zero model calls. [Local results](benchmarks/hooks-local.json)

## Where each approach wins

- **Multi-tool long sessions and overall session cost (Hypercompact):** In the 4-scenario Sonnet 5.5 suite, Hypercompact cut total estimated cost by **33.7%** (`$0.2214` hooks / `$0.2222` hooks + skill vs. `$0.3340` native), outperforming Caveman (`$0.2441` hooks / `$0.2770` hooks + skill). The widest gap appeared in `multi-tool-triage` (`$0.0558` vs. `$0.1009`), where Hypercompact compacted `cargo`, `rg`, and large JSON outputs together (`35,556` to `3,102` bytes) and amortized its concise skill prompt across 6 turns.
- **Standalone response skills (Hypercompact):** Hypercompact's 188-word skill passed **8/8** on both Opus 5.5 and Sonnet 5.5 (vs. **7/8** for Caveman's skill), cut output tokens by **60.5%** on Opus and **38.6%** on Sonnet vs. native, and kept total cost below native on both models because its shorter instructions added far less input-token overhead.
- **Lossless recovery and strict controls (Hypercompact):** In `omitted-line-recovery`, Hypercompact shrank a 21.7 KB log to 641 bytes and recovered line 210 via `hc-hooks show` without re-running `cargo`, while leaving `git diff`, failing checks, and short outputs untouched in `non-regression-control`.
- **Single-command fixtures and failing-test debugging (Caveman):** Caveman's shrink hook achieved lower cost on single-command Claude benchmarks (`$0.1057` vs. `$0.1790` on Opus; `$0.0499` vs. `$0.0787` on Sonnet) and in `debug-fix-retest` (`$0.0566` vs. `$0.0782`). A primary reason is policy difference: `caveman shrink` also compresses noisy output from *failing* commands (such as Turn 1 of `pytest -v`), whereas Hypercompact intentionally preserves failed command output verbatim so error traces are never hidden.
- **Raw output length when combining hooks + skill (Caveman):** `caveman-full` emitted slightly fewer output tokens overall (`2,443` vs. `2,615`), though its larger system-prompt overhead outweighed that saving in total API cost.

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
