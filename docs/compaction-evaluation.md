# Evaluating compaction

A useful benchmark checks whether an assistant can finish its task as well as how much it reads and writes. For the tests already run, see the [benchmark results](benchmark-costs.md).

---

## What to test next

The current live tests use short, repeatable tasks. Longer coding sessions can reveal different problems, such as an assistant needing a detail that appeared much earlier. Future tests should include real coding work, long sessions, structured data and tasks where output should stay unchanged.

For a fair comparison, give each setup the same task, model and conditions. Check the answer and the work performed. For example, a test that asks an assistant to run a command once should count a second run as an extra step, even if the final answer is correct.

Record input and output tokens, cache use, time, extra calls and recovery. Include failed attempts when estimating cost. If one setup requires an extra call to retrieve the original output, that call belongs in its total. Run each task more than once and report how many succeeded.

Cache state also matters. A model can reuse text it has already read, often at a different rate. Compare runs with similar cache conditions and explain when that information is unavailable. The [results guide](benchmark-costs.md#how-to-read-the-results) explains the estimates used in our results.

---

## Related research

These studies explore different approaches and workloads. Their results provide ideas for future tests rather than direct measurements of Hypercompact.

- **Token reduction and cost.** Fewer tokens can still lead to a higher bill when cache behavior changes. [Token Reduction Is Not Cost Reduction](https://arxiv.org/abs/2607.12161v5) · [Context Has a Price](https://arxiv.org/abs/2611.22238)
- **Caveman benchmarks.** Caveman's authors report results for their own tasks and configurations. [CaveBench](https://docs.caveman.so/caveman/benchmarks) · [Trim-2](https://github.com/JuliusBrussee/caveman/blob/main/benchmarks/trim2-bench/results/claude-REPORT.md)
- **Long sessions.** Some compression approaches work differently as a conversation grows. [CompactionBench](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/) · [The Complexity Trap](https://arxiv.org/abs/2508.21433) · [What Does Context Compression Cost an Agent?](https://arxiv.org/abs/2608.16370)
- **Finding the right information.** An assistant needs to locate and use the right tools and context after compression. [Anthropic Tool Search](https://www.anthropic.com/research/advanced-tool-use) · [Factory's evaluation](https://factory.com/news/evaluating-compression) · [ContextBench](https://arxiv.org/abs/2602.05892)

---

## Benchmark protocol

Choose the tasks and success rules before running a comparison. Use the same model and settings for each setup, vary the order of runs, and record all attempts. Publish the task count, successes, token use, estimated costs and important limitations alongside the results. Keep original task data private when it contains sensitive information.

### Multi-turn long-session harness

`tests/long_session_eval.py` runs 4–6 turn sessions (`--resume` in Claude Code, `exec resume` in Codex) across five setups (`native`, `hypercompact-hooks`, `caveman-hooks`, `hypercompact-full`, `caveman-full`) and five scenarios (`debug-fix-retest`, `omitted-line-recovery`, `unknown-query-recovery`, `multi-tool-triage`, `non-regression-control`):

```sh
python3 tests/long_session_eval.py --dry-run
python3 tests/long_session_eval.py --run-live --client claude --model claude-sonnet-5-5 --out /tmp/long-claude.jsonl
python3 tests/long_session_eval.py --summarize /tmp/long-claude.jsonl
```

In `unknown-query-recovery`, the fourth turn asks for a passing case by meaning
and gives neither its line number nor its exact identifier. Nearby decoys
match only part of the description. The checker requires the exact identifier,
an integer duration and exactly one Cargo invocation. Fixture positions and
identifiers are seeded and shared across benchmark arms.

The optional `hypercompact-evidence-mcp` arm adds the workspace-scoped
evidence server to the same hooks setup as `hypercompact-hooks`. The
harness pins the server to the temporary workspace and counts calls to
`artifact_evidence` from client events, separately from command reruns
and provider token usage. Include both arms with identical model settings
and the `unknown-query-recovery` scenario. The existing default set of
arms is preserved.

```sh
python3 tests/long_session_eval.py --dry-run --scenarios unknown-query-recovery \
  --arms hypercompact-hooks hypercompact-evidence-mcp
```

The dry run builds the fixture. A Codex smoke test exercises the benchmark's
MCP settings with an ephemeral client and a loopback Responses API:

```sh
go build -o /tmp/hc-hooks ./cmd/hc-hooks
python3 tests/codex_evidence_smoke.py /tmp/hc-hooks
```

The smoke test verifies that Codex announces the tool, returns exact
original lines, and records one MCP call with zero shell calls. The server
advertises its read-only behavior and receives the temporary artifact store
explicitly. The local codec evaluation also compares the returned evidence
with the CLI. The live arm
requires a separately authorized `--run-live` invocation with the fresh
`hypercomp` and `hc-hooks` binaries on `PATH`.

### Local representation and retrieval evaluation

`tests/router_eval.py` runs without a model or API key. It uses the production
hooks CLI for recovery and a test-only Go command to generate experimental
representations. See the [results, reproduction steps and activation gates](context-router-research.md).

The [adoption decision matrix](context-router-adoption.md) records
the status, validity scope and open gates for each representation.
