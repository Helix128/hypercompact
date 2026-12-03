# Evaluating compaction

A useful benchmark checks whether an assistant finishes its task as well as how many tokens it reads and writes. If a tool-output fold hides something important and forces the model to re-run `cargo test`, that extra run costs more than the bytes you saved. For the tests already run, see [benchmark results](results.md).

## What to test next

Short, repeatable tasks prove the mechanics, but longer coding sessions expose harder failure modes, like an assistant needing a detail from 10 turns ago. Fair comparisons give each setup the exact same task, model, and budget, and count extra reruns or recovery calls as part of the bill.

Cache state matters just as much. When an edit invalidates a provider's prompt prefix cache, the model pays full price to re-read earlier turns, which can wipe out token savings on paper. Always compare runs under similar cache conditions and note when cache telemetry is unavailable. See [how to read the results](results.md#how-to-read-the-results).

## Related research

- **Token reduction vs. actual cost:** Fewer tokens can still raise the bill when prefix caching breaks. [Token Reduction Is Not Cost Reduction](https://arxiv.org/abs/2607.12161v5) · [Context Has a Price](https://arxiv.org/abs/2611.22238)
- **Caveman benchmarks:** External results for Caveman's own tasks and configurations. [CaveBench](https://docs.caveman.so/caveman/benchmarks) · [Trim-2](https://github.com/JuliusBrussee/caveman/blob/main/benchmarks/trim2-bench/results/claude-REPORT.md)
- **Long-horizon compaction:** How compression behaves as sessions grow. [CompactionBench](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/) · [The Complexity Trap](https://arxiv.org/abs/2508.21433) · [What Does Context Compression Cost an Agent?](https://arxiv.org/abs/2608.16370)
- **Finding evidence after compression:** Locating tools and exact lines when details are folded. [Anthropic Tool Search](https://www.anthropic.com/research/advanced-tool-use) · [Factory's evaluation](https://factory.com/news/evaluating-compression) · [ContextBench](https://arxiv.org/abs/2602.05892)

## Benchmark protocol

Pin the tasks, success rules, model, and settings before starting, vary run order, and report all attempts (including failures and reruns).

### Multi-turn long-session harness

`tests/long_session_eval.py` runs 4–6 turn sessions (`--resume` in Claude Code, `exec resume` in Codex) across five setups (`native`, `hypercompact-hooks`, `caveman-hooks`, `hypercompact-full`, `caveman-full`) and five scenarios (`debug-fix-retest`, `omitted-line-recovery`, `unknown-query-recovery`, `multi-tool-triage`, `non-regression-control`).

Validate the harness locally without spending tokens:

```sh
python3 tests/long_session_eval.py --dry-run
```

Run a live session comparison (consumes subscription/API usage):

```sh
python3 tests/long_session_eval.py --run-live --client claude --model claude-sonnet-5-5 --out /tmp/long-claude.jsonl
```

Summarize a completed JSONL run:

```sh
python3 tests/long_session_eval.py --summarize /tmp/long-claude.jsonl
```

In `unknown-query-recovery`, the fourth turn asks for a passing case by meaning without giving its line number or exact identifier, while nearby decoys match only part of the description. The optional `hypercompact-evidence-mcp` arm adds the workspace-scoped `artifact_evidence` server and counts MCP calls separately from shell reruns.

Dry-run the MCP evidence arm on `unknown-query-recovery`:

```sh
python3 tests/long_session_eval.py --dry-run --scenarios unknown-query-recovery --arms hypercompact-hooks hypercompact-evidence-mcp
```

To verify the MCP server end-to-end against a loopback Responses API fixture, first build `hc-hooks`:

```sh
go build -o /tmp/hc-hooks ./cmd/hc-hooks
```

Then run the Codex evidence smoke test:

```sh
python3 tests/codex_evidence_smoke.py /tmp/hc-hooks
```

### Local representation and retrieval evaluation

`tests/router_eval.py` and `tests/router_matrix_eval.py` run offline with zero API calls, using `hc-hooks` for recovery and `tests/routerprobe` for candidate scoring. See [context representation routing](../research/context-routing.md) and the [adoption decision matrix](../architecture/context-router.md) for current readiness and open live-provider gates.
