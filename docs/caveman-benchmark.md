# Hypercompact vs. Caveman in Claude Code

This pilot ran on December 1, 2026 with Claude Code 2.1.333, Sonnet 4.6 at low effort, Hypercompact at `2020618`, and Caveman CLI and proxy 2.1.0. It used the existing Claude Team sign-in and synthetic workspaces. Each run had to execute `cargo test` exactly once and return the exact verification code from its output. The Cargo executable was a deterministic fixture. The model and its reported usage were real.

## Methodology

Each case ran in all four arms. Runs were sequential. The runner shuffled the arm order for each case and repeat with seed `8745`, gave each run a fresh trial ID and verification code, and ran Claude Code without saving its transcript. The output shape and requested operation were identical within each case. Random codes, provider behavior and cache state can vary across reruns.

| Arm | Setup |
| --- | --- |
| Native | Claude Code launched directly with the same model and task flags. |
| Hypercompact | `hypercomp claude` in its default `compact` mode. |
| Caveman Wrap | Caveman’s local compression wrapper with its recovery MCP tool explicitly loaded. The runner checks recovery visibility and the assigned loopback route. |
| Caveman Ultra | Claude Code with the installed Caveman skill body appended to its system prompt and Ultra selected. |

The primary cases contain 150 identical Cargo progress lines, a complete passing suite of 400 test names, and 150 distinct literal diagnostic records. Each ends with a warning containing the code. The follow-up contains 100 JSON records and a top-level `verification_code`. A temporary executable on PATH stands in for Cargo. It accepts exactly the argument `test` and records each invocation separately from its output. Claude Code runs headlessly with Bash, a maximum of four turns and a 75-second timeout. Only Wrap gets the extra recovery tool. [Runner and fixture definitions](../tests/claude_caveman_eval.py)

A pass requires exit status zero, a successful Claude Code result, exactly one recorded Bash invocation, and an exact answer after trimming outer whitespace. The current runner records answer correctness separately. A correct answer following a second Bash invocation still fails the task. Timeouts, unsuccessful results and an unverified Wrap route also cause a nonzero benchmark exit.

The final Claude Code `result` event supplies usage across the run. Total input equals ordinary input plus cache creation plus cache reads. Output stays separate. Elapsed time is wall-clock time from invoking the launcher to process exit, so Wrap’s first startup can contribute. The headline reduction uses `(Wrap input − Hypercompact input) / Wrap input`, with both arms summed across the same main cases. This pilot did not fix cache warmth or reconcile a bill.

## Main comparison

Three workloads ran twice in each of four arms. Input is the sum of ordinary tokens, cache writes and cache reads reported by Claude Code across all turns. Every main run passed and took two turns. Results are aggregate tokens across repeats.

| Workload | Native | Hypercompact | Caveman Wrap | Caveman Ultra |
| --- | ---: | ---: | ---: | ---: |
| Repeated Cargo progress | 45,857 | **42,718** | 48,338 | 49,661 |
| Complete passing Cargo suite | 51,450 | 48,343 | **48,325** | 49,701 |
| Literal output control | **46,456** | 46,465 | 48,329 | 49,671 |
| **Total input** | **143,763** | **137,526** | **144,992** | **149,033** |

Hypercompact used **5.15% less input than Wrap** and **4.34% less than native Claude Code** across the main comparison. It used 11.63% less than Wrap on repeated Cargo progress. Wrap used 18 fewer tokens across two passing-suite runs, a difference of 0.04%. Hypercompact’s hook reduced Cargo progress from 8,139 to 279 bytes and the passing suite from 11,754 to 7,077 bytes. It passed the 8,589-byte literal control through unchanged.

| Arm | Exact-task passes | Ordinary input | Cache writes | Cache reads | Output | Median elapsed |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Native | 6/6 | 24 | 22,723 | 121,016 | 670 | 3.50 s |
| Hypercompact | 6/6 | 24 | 20,227 | 117,275 | 676 | 3.55 s |
| Caveman Wrap | 6/6 | 24 | 14,088 | 130,880 | 734 | 4.37 s |
| Caveman Ultra | 6/6 | 24 | 12,148 | 136,861 | 658 | 3.53 s |

Wrap had fewer cache writes than Hypercompact in this run. The shared account’s cache warmth was uncontrolled and arm order was shuffled within each pair. A subscription has no observed per-token bill here. Ultra was the installed skill body loaded as a system prompt with the Ultra level selected. The fixed short-answer task gives style changes little room to reduce output.

## Structured JSON control

Two additional repeats asked for a top-level value in a JSON document with 100 records. This format is outside Hypercompact’s Cargo parsers. It passed all 12,605 bytes through on both runs. Aggregate input was 51,428 for native, 51,419 for Hypercompact, 100,100 for Wrap, and 49,773 for Ultra. Native, Hypercompact and Ultra each passed 2/2. Wrap ran Bash twice in both repeats, violating the one-call requirement. The second Wrap repeat returned the right code. That answer was recorded separately from task success in the second run. These results show the cost of the extra turns on this workload. They do not identify what caused the extra calls. The Wrap proxy recorded four eligible requests with complete hashes and zero proxy rewrites in each repeat.

## How to reproduce

Use Linux or WSL, Python 3.8 or later, Claude Code with a current native sign-in, and the listed Hypercompact and Caveman versions to match the original setup. Install Hypercompact from the repository and make the Caveman CLI and binaries discoverable on PATH or under `~/.caveman/bin`. The default Ultra skill path is `~/.agents/skills/caveman/SKILL.md`. [Hypercompact installation](../README.md#install-and-launch) · [Caveman installation](https://github.com/JuliusBrussee/caveman#install)

```sh
claude --version
claude auth status
caveman --version
hypercomp --help
```

Run from the repository root. Keep stdout and stderr in separate files. Stdout contains one JSON row per trial, including failures. Stderr includes the proxy audit aggregate. These commands perform actual Claude model calls on the signed-in account.

```sh
python3 tests/claude_caveman_eval.py --run-live --repetitions 2 \
  --cases cargo-progress cargo-tests literal-control \
  > /tmp/caveman-main.jsonl 2> /tmp/caveman-main.stderr
for repeat in 1 2; do
  python3 tests/claude_caveman_eval.py --run-live --cases structured-json \
    > "/tmp/caveman-json-${repeat}.jsonl" 2> "/tmp/caveman-json-${repeat}.stderr"
done
```

The two JSON invocations use separate proxy lifecycles, as in the recorded pilot. Use `--caveman-skill PATH` to select a different skill or `--arms native hypercompact` to run a smaller control. Compare data only when the arms use the same model and workload and the Wrap rows confirm both local routing and recovery visibility. An exit status of `1` means at least one run failed a criterion. Read the generated rows to distinguish task failures from route or recovery failures.

The runner creates temporary state, uses a dedicated loopback port for Wrap and closes its own proxy. In the main comparison, the proxy recorded twelve eligible Messages requests with complete hashes and zero proxy rewrites. This check covers the proxy. Caveman can also change output in the client’s native hooks before transport. [Recorded proxy audit](benchmarks/claude-caveman-2026-12-01-proxy.json)

## Recalculate without model calls

The archived JSONL contains 32 measured rows. It omits transient wrapper diagnostics, introduces a `phase` field, and numbers the separately launched JSON repeats 1 and 2. Missing `answer_correct` fields reflect what the earlier runner recorded and should be treated as unknown. [Per-run data](benchmarks/claude-caveman-2026-12-01.jsonl)

From the repository root, run the following. To summarize a new JSONL file, replace the path and use one phase per file.

```sh
python3 - docs/benchmarks/claude-caveman-2026-12-01.jsonl <<'PY'
from collections import defaultdict
import json
from pathlib import Path
from statistics import median
import sys

groups = defaultdict(list)
for line in Path(sys.argv[1]).read_text().splitlines():
    row = json.loads(line)
    phase = row.get("phase", "rerun")
    groups[phase, row["case"], row["arm"]].append(row)
    groups[phase, "all", row["arm"]].append(row)

for key, rows in sorted(groups.items()):
    passed = sum(row["passed"] for row in rows)
    usage_fields = (
        "total_input", "input_tokens", "cache_creation_input_tokens",
        "cache_read_input_tokens", "output_tokens",
    )
    aggregates = {}
    for field in usage_fields:
        values = [row.get(field) for row in rows]
        aggregates[field] = sum(values) if all(value is not None for value in values) else "unknown"
    times = [row["seconds"] for row in rows if "seconds" in row]
    print(*key, f"{passed}/{len(rows)} passed", aggregates,
          f"median {median(times):.2f}s" if times else "median unknown")

if ("main", "all", "hypercompact") in groups:
    def input_total(arm):
        return sum(row["total_input"] for row in groups["main", "all", arm])

    wrap = input_total("wrap")
    print(f"Main input reduction vs. Wrap: {(wrap - input_total('hypercompact')) / wrap:.2%}")
PY
```

These runs establish a comparison on narrow, deterministic tool workloads. Open-ended coding tasks, billing and statistically reliable latency comparisons remain unmeasured. [Wider evaluation plan](compaction-evaluation.md)
