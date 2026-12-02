# Compaction evaluation

The unit of comparison is a complete task with a fixed client and model. Local evidence covers transport, transformation and recovery. A live Claude Code pilot compared Hypercompact with Caveman on deterministic tool workloads. Billing and open-ended task quality remain unmeasured. [Codex transport](codex-compaction.md#transport-smoke-test) · [Claude measurements](claude-usage.md#verification-and-measurement) · [Live Caveman comparison](caveman-benchmark.md)

## Published evidence

| Study | Reported result and implications |
| --- | --- |
| Token Reduction Is Not Cost Reduction | Its strongest Claude Code compression reduced tool-output tokens by 38.4% and increased billed cost by 6.8%. The correlation with cost reduction was 0.15. Count added retrieval and attempts, and preserve literal edit anchors. [Preprint v5](https://arxiv.org/abs/2607.12161v5) |
| Context Has a Price | In more than 20,000 open-model runs, pruning observations saved 19–36% without a discount and cost 38–116% more with cache reads at one-tenth price. Measure cached continuity and TTL sensitivity. [Preprint](https://arxiv.org/abs/2611.22238) |
| CaveBench | Caveman Wrap plus its skill used 591,673 input tokens versus 885,793 in 18 deterministic trials. The reduction was 33.2% with a 14.6–48.5% interval and 18/18 correct answers. Add open-ended tasks before claiming broader benefit. The author's separate trim-2 benchmark reports 16.3% lower input, 42.9% lower cost and 32/32 passing cases. [CaveBench](https://docs.caveman.so/caveman/benchmarks) · [Trim-2](https://github.com/JuliusBrussee/caveman/blob/main/benchmarks/trim2-bench/results/claude-REPORT.md) |
| CompactionBench | Of 13.5 million Copilot sessions and 760 million calls, the 7.8% of sessions that compacted accounted for 44.2% of tokens. Test long sessions separately and weight fleet estimates by actual traffic. [Microsoft Research](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/) |
| The Complexity Trap | Simple masking competed with summarization, with outcomes varying by agent and model. Use a deterministic reference arm and include the expense of creating and retrieving summaries. [Paper](https://arxiv.org/abs/2508.21433) · [Reproduction](https://github.com/JetBrains-Research/the-complexity-trap) |
| What Does Context Compression Cost an Agent? | Replacing useful state with irrelevant content increased retrieval 57% in a controlled setting without significantly changing completion. The sliding window setting in ALFWorld did not show the same effect. Count retrieval separately from useful execution. [Preprint](https://arxiv.org/abs/2608.16370) |
| Anthropic Tool Search | Deferred discovery improved MCP selection accuracy from 49% to 74% on Opus 4 and 79.5% to 88.1% on Opus 4.5. Test discovery overhead and recall of rare tools. [Anthropic](https://www.anthropic.com/research/advanced-tool-use) |
| Factory and ContextBench | Factory evaluates recall, artifacts, continuation and decisions. ContextBench tracks what agents explore and actually use. Build verifiers for literal paths, ranges and results. [Factory](https://factory.com/news/evaluating-compression) · [ContextBench](https://arxiv.org/abs/2602.05892) |

## Accounting per attempt

Record the resolved model, pricing date, provider, service tier where applicable, attempt ID and usage completeness. Calculate token cost by applying the correct rate to each counter. Keep estimated token cost distinct from reconciled bills and any provider tool charges. Preserve unavailable fields as unknown and count incomplete streams as attempts.

| Provider | Usage formula |
| --- | --- |
| OpenAI Responses | Ordinary input equals `usage.input_tokens` minus `input_tokens_details.cached_tokens` and any `cache_write_tokens` separately billed. Use `cache_write_tokens_details.ttl_30m_tokens` and `ttl_12h_tokens` for write tiers where available. Older profiles without a separate write tariff subtract reads only. Output totals already include their reasoning tokens. [OpenAI caching](https://developers.openai.com/api/docs/guides/prompt-caching) |
| Claude Messages | `usage.input_tokens` is ordinary input. Add `cache_read_input_tokens` and `cache_creation_input_tokens` for total input. Use the 5-minute and one-hour counters in `cache_creation` to price known writes. With `usage.iterations`, count each iteration, including compaction, once. [Claude caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching) · [Iteration accounting](https://platform.claude.com/docs/en/build-with-claude/compaction-threshold) |

An example with 1,000 ordinary, 4,000 read, 3,000 short-write and 4,000 long-write tokens costs 0.01515 in input at illustrative rates of 1, 0.10, 1.25 and 2.50 per million. Add output for a complete estimate. For a stable prefix, cache pricing benefits one write and `n` reuses when `write + n × read < (1 + n) × ordinary`. Count a new write after the TTL expires.

## Benchmark protocol

1. Freeze corpus revision, model, client, effort, permissions, steps, time, pricing and success criteria. Use six task families from the [proxy pilot](proxy.md#evaluation) and reserve at least one task per family.
2. Compare native and transparent integration first. Then run folding, aggregation, structured views and the full pipeline, including leave-one-out variants. Test native compaction, learned summaries, catalog deferral and output style independently. Pin Caveman Ultra, Wrap and the published combined recipe when supported.
3. Alternate order within task pairs. Establish cold and warm states with actual cache counters. Include one-turn calls, immediate reuse, expired entries and human pauses. Count warmup in the appropriate arm.
4. Verify with executable tests, exact text and paths, required values and types, retained decisions, next actions, and rare tool selection. Exercise literal edit anchors, negation, Spanish prompts, contradictory parallel evidence, and full-read requests.
5. Report success, all attempts, input and output tokens, cache tiers, time to first token, total latency, additional calls and recoveries. Calculate cost per solved task as the sum of all attempt costs divided by the number solved. A run with zero solves has undefined cost per solve.
6. Preregister the non-inferiority margin and use 95% intervals based on resampling whole task pairs, with their repeats grouped. Require the lower success bound above the negative margin and the upper cost-per-solved-task change bound below zero. Apply the [release gates](proxy.md#evaluation) as well. Keep uncertain variants experimental.

Publish one row per client, version, model and technique. Include the corpus revision, arms, task counts, eligible share, success and interval, tokens, cache, recovery cost, p95 and decision. Release safe reproductions while keeping private originals in local session storage.
