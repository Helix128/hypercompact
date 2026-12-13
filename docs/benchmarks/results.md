# Benchmarks

These benchmarks measure two parts of Hypercompact on Claude Opus 5.5 and Claude Sonnet 5.5: the tool-output hooks, which shorten what the model reads from a command, and the response skills, which keep what it writes concise. A multi-turn suite combines both. Every suite compares against the unmodified native client on the same tasks, fixtures, and seeded order.

> [!NOTE]
> **Currency:** Live side-by-side runs of Native vs. Hypercompact `v0.1.7` vs. `v0.2.0` (`--router` and `artifact_evidence` MCP) across Claude Opus 5.5, Claude Sonnet 5.5, and Codex CLI (`gpt-6.2-sol`) were added on December 3, 2026 ([v0.1.7 vs v0.2.0 results](#live-v017-vs-v020-comparison-december-3-2026)). The local recovery suite ([hooks-local.json](hooks-local.json)) and 7-arm local matrix ([router-local-matrix.json](router-local-matrix.json)) were also measured on `v0.2.0` (zero paid API calls). The historical Caveman comparison tables further below are from December 2, 2026 (`v0.1.x` hooks).

## How to read the results

Token prices use standard Claude API equivalents as of December 2, 2026 ([pricing calculator](../../tests/benchmark_costs.py) · [Claude pricing](https://platform.claude.com/docs/en/about-claude/pricing)). Live runs used existing sign-ins, so cache warmth varied. Compare task pass rate first and estimated cost second.

- Single-command tool output: four tasks run twice on each model (Cargo progress, a passing suite, literal diagnostics, and JSON). The Caveman runs load its shrink hook and engine, and a saved rewrite flag confirms when the hook offered a replacement command.
- Response skills: four tasks (an incident update, a developer diagnosis, an operator handoff, and a strict JSON reply), checked for key details and exact JSON formatting. Skill bodies are supplied directly as instructions, so these runs do not test client discovery.
- Long multi-turn sessions: four 4–6 turn scenarios on Claude Sonnet 5.5 with `--resume`: `debug-fix-retest` (failing pytest, edit `calc.py`, retest, JSON), `omitted-line-recovery` (21 KB Cargo log, follow-ups, recover line 210), `multi-tool-triage` (`cargo` + `rg` + JSON report, synthesis, JSON), and `non-regression-control` (`git diff` + failing check + short check, JSON).

### Limitations of these numbers

- Cache TTL pricing: estimated USD prices cache writes at the 1-hour TTL rate, which matches subscription sessions. The API default is a 5-minute TTL, which would make the same runs roughly 26–33% cheaper. That range is an estimate, not a recomputation. New harness rows record `ephemeral_5m_input_tokens` and `ephemeral_1h_input_tokens` per turn, and `tests/benchmark_costs.py` accepts `ttl="5m"` to reprice them.
- Local matrix tokenizer: the local matrix counts tokens with `o200k_base`, an OpenAI tokenizer. It underestimates Claude token counts, so absolute token and cost figures there are indicative only.
- Sample size: most live comparisons have a small n (a handful of runs per cell), so differences are not statistically significant. The long-session harness now defaults to 5 repetitions as the minimum.
- Hypercompact arm configuration: the historical live arms launched `hypercomp claude --mode compact` with `--setting-sources ""`. The temporary settings in those builds lacked a `SessionStart` hook. The `hc-installed` and `native-noop-sessionstart` arms in `tests/long_session_eval.py` were absent from these runs. The current launcher includes `SessionStart` for compaction resumes.

## Local native hook comparison

The same synthetic Claude and Codex hook payloads ran against the pre-integration build (`b869f3e`) and the integrated compact-mode build, five iterations per case. Both recovered all 27 shortened fixtures byte for byte and kept all four controls unchanged. The aggregate covers the 27 shortened fixtures. [Harness](../../tests/hooks_bench.py) · [Reproduction](../guides/setup.md#reproduce-the-local-benchmark)

| Fixture | Original bytes | Pre-integration view bytes | Integrated view bytes |
| --- | ---: | ---: | ---: |
| All shortened fixtures | 221,953 | 79,260 (64.29% smaller) | 55,534 (74.98% smaller) |
| pytest, per client | 7,641 | 5,791 | 470 |
| Vitest, per client | 5,581 | 4,250 | 209 |
| `gh` JSON, per client | 6,882 | 2,574 | 2,402 |
| Claude MCP JSON | 15,062 | 8,530 | 3,872 |

A separate same-session Claude pytest check opened a state created by the baseline binary with the integrated build. The replayed legacy view stayed byte-identical. A fresh call used 470 bytes and a later identical call used 179 bytes. Every reference recovered the exact original. In one run, the local `routerprobe` estimator counted 3,006 tokens for the original, 2,315 for the legacy view, 220 for the fresh view and 79 for the repeat. Generated recovery IDs can shift these estimates slightly.

The token figures are local estimates. The comparison made no model calls and collected no provider cache or billing data. Separate hook smoke tests exercised manual and automatic lifecycle payloads, and client smoke tests used real Claude and Codex executables with loopback APIs. Interactive compaction delivery and its effect on task success remain unmeasured. [Hook smoke test](../../tests/hooks_smoke.py) · [Claude smoke test](../../tests/claude_code_smoke.py) · [Codex smoke test](../../tests/codex_transport_smoke.py)

## Live v0.1.7 vs. v0.2.0 comparison (December 3, 2026)

![Hypercompact v0.1.7 vs v0.2.0 live comparison on Claude Opus 5.5 and Sonnet 5.5.](../assets/benchmark-v01-vs-v02.png)

All `v0.1.7` vs. `v0.2.0` runs below used the official GitHub Release binaries side by side, with identical seeds and tasks.

### Single-command tool output (v0.1.7 vs. v0.2.0)

**Claude Opus 5.5** ([per-attempt data](tools-opus-v02.jsonl)):

| Setup | Passed | Input tokens | Output tokens | Estimated API USD |
| --- | ---: | ---: | ---: | ---: |
| Native | 8/8 | 108,738 | 1,556 | $0.335482 |
| Hypercompact `v0.1.7` hooks | 8/8 | 85,301 | 1,952 | $0.202948 |
| Hypercompact `v0.2.0` hooks | 8/8 | 85,284 | 2,197 | **$0.187049** |
| Hypercompact `v0.1.7` hooks + skill | 8/8 | 94,293 | 1,816 | $0.206285 |
| Hypercompact `v0.2.0` hooks + skill | 8/8 | 94,338 | 1,847 | $0.207561 |
| Hypercompact `v0.2.0` `--router` | 8/8 | 89,889 | 1,849 | $0.237599 |

**Claude Sonnet 5.5** ([per-attempt data](tools-sonnet-v02.jsonl)):

| Setup | Passed | Input tokens | Output tokens | Estimated API USD |
| --- | ---: | ---: | ---: | ---: |
| Native | 8/8 | 109,454 | 1,114 | $0.163537 |
| Hypercompact `v0.1.7` hooks | 8/8 | 86,073 | 1,447 | $0.096673 |
| Hypercompact `v0.2.0` hooks | 8/8 | 86,025 | 1,392 | **$0.085498** |
| Hypercompact `v0.1.7` hooks + skill | 8/8 | 95,020 | 1,280 | $0.097851 |
| Hypercompact `v0.2.0` hooks + skill | 8/8 | 95,047 | 1,312 | $0.098392 |
| Hypercompact `v0.2.0` `--router` | 8/8 | 90,615 | 1,242 | $0.112810 |

### Response skills (v0.2.0)

| Model | Setup | Passed | Input tokens | Output tokens | Estimated API USD | Data |
| --- | --- | ---: | ---: | ---: | ---: | --- |
| Claude Opus 5.5 | Native | 8/8 | 24,818 | 3,219 | $0.102266 | [skills-opus-v02.jsonl](skills-opus-v02.jsonl) |
| Claude Opus 5.5 | Hypercompact `v0.2.0` skill | 8/8 | 28,970 | 1,601 | **$0.098091** | [skills-opus-v02.jsonl](skills-opus-v02.jsonl) |
| Claude Sonnet 5.5 | Native | 8/8 | 24,210 | 2,943 | $0.048039 | [skills-sonnet-v02.jsonl](skills-sonnet-v02.jsonl) |
| Claude Sonnet 5.5 | Hypercompact `v0.2.0` skill | 8/8 | 28,322 | 2,256 | **$0.043550** | [skills-sonnet-v02.jsonl](skills-sonnet-v02.jsonl) |

### Long multi-turn sessions — Claude Sonnet 5.5 (5 scenarios)

Includes the new `v0.2.0` `unknown-query-recovery` scenario alongside `debug-fix-retest`, `omitted-line-recovery`, `multi-tool-triage`, and `non-regression-control` ([per-attempt data](long-sonnet-v02.jsonl)):

| Setup | Passed | Input tokens | Output tokens | Estimated API USD | Tool calls | MCP calls |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Native | 3/5 | 785,412 | 4,064 | $0.380476 | 9 | 0 |
| Hypercompact `v0.1.7` hooks | 4/5 | 659,492 | 3,839 | $0.244859 | 9 | 0 |
| Hypercompact `v0.1.7` hooks + skill | 4/5 | 640,456 | 3,596 | $0.249460 | 9 | 0 |
| Hypercompact `v0.2.0` hooks\* | 3/5 | 508,464 | 2,547 | $0.184451 | 8 | 0 |
| Hypercompact `v0.2.0` hooks + skill | 4/5 | 639,132 | 3,206 | $0.244082 | 9 | 0 |
| Hypercompact `v0.2.0` + MCP | 4/5 | 639,378 | 3,888 | **$0.242039** | 9 | 0 |
| Hypercompact `v0.2.0` `--router` | 4/5 | 723,369 | 3,691 | $0.295123 | 9 | 0 |

\*`hc-v0.2.0-hooks` timed out on one turn of `debug-fix-retest` (usage incomplete for that turn); it passed the other 3 non-`unknown-query-recovery` scenarios. At `--effort low`, `unknown-query-recovery` failed across all 7 arms (including `native`), and the model did not invoke `artifact_evidence` (`MCP calls = 0`). `--router` passed 4/5 but cost more (`$0.295123`) than default `v0.2.0` (`$0.244082`), which is why it stays opt-in.

### Long multi-turn sessions — Codex CLI (`gpt-6.2-sol`, 5 scenarios)

Measured across the same 5 scenarios on Codex CLI (`gpt-6.2-sol`, `--effort low`; [per-attempt data](long-codex-v02.jsonl)):

| Setup | Passed | Input tokens | Output tokens | Estimated API USD | Tool calls | MCP calls |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Native | 2/5 | 3,734,560 | 5,468 | $1.331972–$2.950640 | 4 | 0 |
| Hypercompact `v0.1.7` hooks | 2/5 | 3,486,664 | 4,983 | **$1.139215–$2.486113** | 4 | 0 |
| Hypercompact `v0.2.0` hooks | 2/5 | 3,525,619 | 4,693 | $1.262392–$2.798929 | 4 | 0 |
| Hypercompact `v0.2.0` hooks + skill | 2/5 | 3,560,449 | 4,474 | $1.195769–$2.628227 | 4 | 0 |
| Hypercompact `v0.2.0` + MCP | 2/5 | 3,708,745 | 5,005 | $1.145210–$2.464889 | 4 | 0 |
| Hypercompact `v0.2.0` `--router` | 1/5 | 3,616,609 | 4,845 | $1.123722–$2.426691 | 4 | 0 |

All default `v0.1.7` and `v0.2.0` arms matched `native`'s 2/5 pass rate (`omitted-line-recovery` and `unknown-query-recovery`), and `hc-v0.2.0-mcp` cut estimated cost by ~14.0%–16.5% vs. `native`. `--router` dropped to 1/5 because it also failed `unknown-query-recovery`.

## Tool-output compaction (December 2, 2026 vs. Caveman)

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

The local suite feeds synthetic tool events to the Claude and Codex hooks. It checks that every compacted output can be recovered byte for byte, and that short outputs, diffs, and failures are left intact. Across 31 test rows (27 compacted, 4 untouched controls), compacted output shrank by 63.86% (`221,952` to `80,211` bytes), with 100% exact recovery and 9.30 ms median latency. The suite makes no model calls. [Local results](hooks-local.json)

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

### Why `hc-current` scores 0.50 success in the local matrix

Note: `success_rate` and `semantic_success_rate` are heuristic proxies (literal or part-wise substring presence in the text the model would see). They do not measure real task success; no model runs the tasks.

Reproduced offline with the repository's `hypercomp` (then named `hc-hooks`; no model calls): the two failing scenarios match the archived `bytes_after` exactly (`4,672` and `2,593`). `success` in `tests/router_matrix_eval.py` requires every fact and every entity to appear as a literal substring of the text the model would see, and recovery runs only when a scenario defines a `query` that is missing from the view.

- `compiler-diagnostics` (entity recall 0.5): the grep-hit codec hoists the path into a `# root: src/generated/diagnostics/` header and a `## compiler_fixture.rs` heading, so the literal `src/generated/diagnostics/compiler_fixture.rs` no longer appears.
- `gh-json` (entity recall 0.0): the uniform-record codec turns the JSON into a tab-separated table, so the literal `"number":` and `"title":` no longer appear. This scenario has no `query`, so no recovery was attempted.

Both views keep the information and a `hypercomp show <id>` (then `hc-hooks show <id>`) recovery reference. So the 0.50 reflects surface-form changes in a lossless re-encoding, and no data was lost. The `index` and `progressive` arms inherit it because they reuse the same view. The harness was too strict, so `tests/router_matrix_eval.py` now also records `semantic_entity_recall` and `semantic_success` per scenario record (entities may be split into parts that must all appear) and exposes `semantic_success_rate`. The archived [router-local-matrix.json](router-local-matrix.json) was regenerated offline on the current build (tiktoken 0.12.0, `o200k_base`, zero paid calls): strict `success_rate` stays at 0.50 for `hc-current`, `index`, and `progressive` (0.75 for both routers, 1.00 for `native` and `caveman`), while `semantic_success_rate` is 1.00 for every arm. `hc-current` input is now 2,911 tokens, down from 2,953, because of the shorter fold marker.

## Fold ratio and fidelity after the T008 fold fixes (offline, synthetic)

Byte ratio is after/before (lower is better), default non-router path, from `go test -run TestRatioReport -v ./internal/domain/compact` (fixtures in `internal/domain/compact/fixtures_test.go`). The `failing-test` kind is what the hooks use for any non-zero exit.

| Fixture | Kind | Before | After |
|---|---|---:|---:|
| 400-line timestamped log + 1 ERROR (22.8 KB) | failing-test (exit != 0) | 1.000 | 0.018 |
| same log | auto (exit 0) | 0.758 (mis-routed to grep fold) | 0.018 |
| 150 `go test -v` pass pairs, names with `Error`/`Failover` | failing-test | 1.000 | 0.030 |
| 150 `go test -v` pass pairs, same names | auto | 0.283 | 0.283 (names list kept by design) |
| `ls -la`, 300 files | auto | 0.020 (file names dropped) | 0.380 (all file names kept); 0.008 with the T019 listing fold |
| `ps aux`, 150 rows | auto | 0.041 (PIDs, worker names dropped) | 0.354 (all kept); 0.338 with the T019 listing fold (re-measured T020) |
| `kubectl get pods`, 120 rows | auto | 0.061 (pod names dropped) | 0.424 (all kept); 0.041 with the T019 listing fold |
| gcc/tsc error flood, Go panic dump (exit != 0) | failing-test | 1.000 | 1.000 for header-only gcc/tsc floods (every diagnostic line kept; see below); T020 block fold: Go panic dump 0.071, multi-line gcc/tsc/rustc 0.2-0.6 |

The ratio rise on `ls`/`ps`/`kubectl` in the T008 column was deliberate (superseded for these three formats by the T019 listing fold below): unique identifiers (file names, PIDs, pod names, hashes) now stay visible instead of requiring a `hypercomp show --lines` round trip. Timestamps and short counters are not treated as identifiers, so logs still collapse to about 0.02. If the identifier list would cost more than half of the omitted bytes it is dropped and the lines stay recoverable through the pointer.

### hooks_bench before/after (offline, `tests/hooks_bench.py`, local binaries, no model calls)

Merge-base `071776c` vs HEAD. After the T008 identifier-listing change, `uniqueKeyLines` skips high-cardinality noise tokens (`0x...` addresses, hex-valued `key=<8+ hex>` tokens, uuids). Before this follow-up the generic-log case listed every `addr=0x...` token (422 -> 3,590 B).

| Case (claude/codex rows) | Merge-base after_bytes | HEAD after_bytes |
|---|---:|---:|
| generic-log | 422 | 422 |
| all other 29 rows (cargo, go-tests, pytest, vitest, rg, find, gh-json, generic-huge, git-diff, failing-test, mcp-json, ...) | unchanged | unchanged (identical per case) |
| **aggregate** | **79,260 (64.29% reduction)** | **79,260 (64.29% reduction)** |

All 31 rows recover byte-exact; controls untouched. `hooks_bench.py` has no `ls`/`ps`/`kubectl` case; see the T019 paragraph below.

**`ls -l` / `ps aux` / `kubectl get pods` (T019, resolves the earlier identifier-listing trade-off).** Listing the identifiers of every row grew these outputs 7-19x and, on realistic mixed output, the generic similar-line fold still dropped the rows that matter (T018: `ps` kept 0 of 5 anomalies, `kubectl` 2 of 9). A detector-gated pre-fold now handles exactly these three formats (strict header/row shape; `ls -lh`, `ps -ef`, `-o wide`, CRLF, long-iso dates or any malformed row fall back to the generic fold unchanged). It keeps every anomaly row verbatim (cap 400 B per row), groups normal rows per class, always lists every `ps` PID (normal rows keep user, PID and the full command; a class is the user plus the full command with digits intact, never normalised, truncated or arg-cut, so a different user, path, argument or port number is always a separate class; classes of 3 or fewer rows print each `PID command` verbatim and larger classes print their command once, capped at 400 B, with the PID list; the guarantee is that every distinct user+command appears in the `ps` view, and if that many distinct commands make the view not compact enough the listing fold returns and the generic fold runs unchanged, never a view that hides commands to look small), pattern-compresses `ls` names (`report_{000..296/4}_final.csv`), counts hash-named files instead of listing them (since T020 only 8+ hex runs containing a letter count as hash-like; names with pure digit runs such as `backup_20240101.tar` are listed, range-compressed, at most 40 values per pattern, the rest as `+N more`), and reports pod names of healthy pods as per-class counts only. `Completed` pods form their own class and are never counted as `Running`. The original stays byte-exact recoverable through the standard `hypercomp show <id>` pointer. Offline, deterministic fixtures (`internal/domain/compact/listing_test.go`: interleaved name families, setuid/world-writable/huge/symlink files, zombie/D-state/stopped/98% CPU/400+ B command line processes, CrashLoopBackOff/Pending/ImagePullBackOff/Error/OOMKilled/Terminating pods, restarted and 1/2-ready Running pods, Completed jobs), view bytes / original bytes:

| Fixture (rows) | Generic fold (before) | Listing fold (after) | Anomaly rows kept |
|---|---:|---:|---|
| `ls -la` mixed, 100 / 300 / 500 | 1.000 / 0.262 / 0.158 | 0.098 / 0.035 / 0.021 | 6/6 |
| `ps aux` mixed, 100 / 250 / 500 | 1.000 / 0.328 / 0.167 | 0.272 / 0.193 / 0.171 | 5/5, all PIDs and every distinct command visible |
| `kubectl get pods -A` mixed, 100 / 300 / 500 | 1.000 / 0.266 / 0.162 | 0.187 / 0.068 / 0.041 | 8/8 |
| homogeneous T008 `ls -la` 300 | 0.380 | 0.008 | n/a |
| homogeneous T008 `ps aux` 150 | 0.354 | 0.338 (re-measured T020 with the digit-intact class: the 150 rows form many distinct user+command classes, so the view lists every PID and command) | n/a |
| homogeneous T008 `kubectl get pods` 120 | 0.424 | 0.041 | restarted pod kept |

Keeping digits in the `ps` class makes the mixed fixture (one `python worker.py --id N` command per row group) fold less than a digit-normalised class would (0.151 / 0.094 / 0.075 before); at 500 rows the listing view (0.171) is now marginally larger than the generic fold (0.167), which hides those commands. Ratios depend on the fixture mix (these are more regular than the T018 prototype fixtures, where the same strategy measured 0.09-0.16 / 0.075-0.15 / 0.03-0.14). Normal-row columns that the view drops (`ls` dates/sizes, `ps` VSZ/RSS/START/TIME, `kubectl` AGE and the names of healthy pods) are only available through the recovery pointer. `hooks_bench.py` has no `ls`/`ps`/`kubectl` case and none of its 17 formats trigger the detectors (guarded by `TestListingDoesNotTriggerOnOtherFormats`), so no case was added there and its baseline semantics are untouched: 31 rows, aggregate `221,953` -> `79,260` bytes (64.29%), all `recovered_exact`.

A pure single-file or multi-file `file:line:col: error:` flood now uses the lossless columnar diagnostics view on the default path (about 0.8 or better when the file path is long). Mixed compiler output (a trailing `make: ***` line, tsc `(l,c)` form, rustc two-line form) is not matched yet, so those stay at 1.000.

`python3 tests/fidelity_eval.py <hypercomp>`: 4/4 before and after, identical sizes (literals 7197 -> 430 B, negations 6961 -> 376 B, exit_codes 6479 -> 291 B, recovery ok), so no recall regression.

## Where each approach wins

In long multi-turn sessions, Hypercompact had the lowest cost in all three noisy scenarios (`debug-fix-retest` at `$0.0531`, `omitted-line-recovery` at `$0.0442`, and `multi-tool-triage` at `$0.0562`). The fold happens before the model reads the huge log, and `hc-hooks show` recovers line 210 of a 21.7 KB log without re-running `cargo`. Total estimated cost fell 40.7% (`$0.1980` hooks + skill vs. `$0.3339` native). That beats Caveman's `$0.2436` (hooks) and `$0.2803` (hooks + skill), and Hypercompact also wrote the fewest output tokens (`2,491` vs. `2,673`).

For standalone response skills, Hypercompact passed 8/8 on both Opus 5.5 and Sonnet 5.5 (Caveman passed 7/8). It cut output tokens by 60.5% on Opus and 38.6% on Sonnet, with much less input prompt overhead than Caveman. On isolated single-command fixtures that need no recovery, Caveman's shrink hook trimmed medium fixtures harder (`$0.1057` vs. `$0.1790` on Opus; `$0.0499` vs. `$0.0787` on Sonnet). It can do that because it discards the original instead of keeping a recoverable copy.

## Reproduce

<details>
<summary>Local and live reproduction commands (run from repo root)</summary>

Run the local hooks benchmark (zero model calls):

```sh
python3 tests/hooks_bench.py /path/to/hypercomp
```

Run the 7-arm local matrix (zero model calls, requires `tiktoken==0.12.0`):

```sh
python3 tests/router_matrix_eval.py /path/to/hypercomp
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

**Fold defect fixes (T020).** `foldWeb`/`foldGeneric` can no longer return a changed view without a recover pointer (a pointer line is appended or the original is returned; `compactEnough` now requires one; regression seed `"\n"x11 + "0"` in `FuzzFoldRecoverable`). New block fold (`diagfold.go`) for multi-line gcc/tsc/rustc diagnostics and Go/Rust stack dumps: keeps header, `-->`/file:line lines, diagnostic-word lines, the first 3 frames per stack and a counts line (errors, warnings, frames, omitted lines); drops source snippets, carets, repeated context lines and deeper frames, all recoverable via the bare pointer. The generic fold keeps ps Z/D/T/X state rows and CrashLoopBackOff/Error/Evicted (and similar) pod rows verbatim. Listing fold: ps small-class group is labelled `[user: few-row commands]` so a command named `small` is unambiguous; private-permission directories (`drwx------`) form their own `private-dir` class with names listed. `hooks_bench.py` aggregate stays 79,260 bytes, fidelity 4/4.
