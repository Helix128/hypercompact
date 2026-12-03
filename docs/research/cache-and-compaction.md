# Prompt compaction and provider cache research

Long-running coding agents pay for context twice: once as raw input tokens, and again when an edit to the history breaks the provider's prefix cache. This note collects each provider's caching rules and the recent (2025–2026) research on cache-aware compaction.

---

## How providers cache

| Provider | Trigger and granularity | Minimum | Write vs. read cost | What breaks the cache |
| --- | --- | --- | --- | --- |
| Anthropic Claude | Up to 4 explicit breakpoints, plus automatic top-level `cache_control` | 512 tokens (Claude 5.5) | 5m TTL: `1.25x` write, `0.05x–0.1x` read, so it pays off on the first read. 1h TTL: `2x` write, pays off in about 2 reads. | Changing the `tools` → `system` → `messages` prefix, switching between 5m and 1h TTL mid-session, timestamps or whitespace before a breakpoint |
| OpenAI GPT / Codex | Automatic prefix caching | 1,024 tokens (plus 128-token blocks on block-aligned models) | Roughly 50% or more off reads. Inactivity TTL of 5–10m, up to 1h off-peak. | Reordering tool JSON schemas, dynamic metadata near token 0, a static prefix sitting close to 1,024 tokens |
| Google Gemini | Implicit prefix caching, plus explicit `caches.create()` | 2,048 (2.5) to 4,096 (Gemini 4) tokens | Up to 95% off reads. Rolling in-memory TTL of up to 24h. | Changing `thinking_level` or the thinking budget, toggling `response_schema` (JSON mode), reordering non-deferred tools |

### Rules for each provider

**Anthropic Claude**

- Keep the prefix order fixed: `tools`, then `system`, then append-only `messages`.
- Pick one TTL and stick with it: `5m` for interactive loops, `1h` for sparse or background work.
- Watch `cache_read_input_tokens` against `cache_creation_input_tokens` every turn. A sudden read of `0` means the prefix changed.

**OpenAI / Codex**

- Pad static instructions and tool schemas past **1,152–1,280 tokens**, so small variations never drop below the 1,024-token floor.
- Freeze the tool array order and the JSON key serialization across turns.
- Push volatile fields (timestamps, turn counters, the user query) to the end of the prompt.

**Google Gemini**

- Load large tool catalogs lazily (`defer_loading: true` or `tool_search`) so the static prefix stays small and stable.
- Keep `system_instruction`, `generation_config`, `thinking_level` and `response_schema` constant within a cached session.
- Group requests that share a prefix close together in time, to avoid rolling in-memory eviction.

---

## Key papers (2025–2026)

| Paper | What it found |
| --- | --- |
| *Cache-Aware Prompt Compression (CAPC)*, Song, Jul 2026 ([arXiv](https://arxiv.org/abs/2607.12161v5)) | Query-aware compressors invalidate prefix caches on every turn and can raise the total bill. Proposes query-agnostic compression with explicit cache-control breakpoints. |
| *Cache Engineering for Agents (AKV)*, Fu et al., Oct 2026 | Rewriting text history forces expensive server-side re-prefills. Adds explicit KV operations (`drop`, `repos`) to a stateful serving engine so tool loops keep their cache. |
| *Practical Online KV Cache Compaction for LLM Agents*, Liu et al., Aug 2026 | Names the delayed-utility problem: evicting tokens right after a tool call hurts later turns that need an overlooked detail. Boundary and proxy compaction cut KV footprint by about 80% with accuracy intact. |
| *StepKV*, Aug 2026 | Replaces flat token pruning with step-level retention units, so early tool observations survive for later reasoning. |
| *ReCAP*, Yang et al., Sep 2026 | Swaps LLM-based summarization for a persistent graph of message importance, cutting compaction latency by about 95%. |
| *SealKV* and *Contexture*, Nov–Dec 2026 | Low-bit trellis-coded KV quantization (`SealKV`, up to 6.6× less memory) paired with multi-tenant runtime eviction (`Contexture`) at the serving layer. |

Earlier work we already track: *Token Reduction Is Not Cost Reduction*, *Context Has a Price*, *CompactionBench*, *The Complexity Trap* and *LLMLingua*. [Related research](../benchmarks/evaluation.md#related-research)

---

## What this means for Hypercompact

1. **Fold at ingestion, not afterwards.** Compacting tool output before it enters the message array (through `hc-hooks`) leaves every earlier turn byte-identical, so prefix caches survive on Anthropic, OpenAI and Gemini.
2. **Lossless recovery answers delayed utility.** Because the exact original stays on disk (`hc-hooks show --lines`), the model never permanently loses an early observation. It pays only for the lines it later needs. That is the failure Liu et al. and *StepKV* describe.
3. **Fold passing tests even when the suite fails.** Folding `PASSED` and `... ok` lines in a non-zero run trims noise without hiding failures or stack traces, which helps debug loops and stays deterministic.
4. **Next for `hc-proxy`.** Canonicalize tool-definition JSON key order, avoid changing `thinking_level`, `response_schema` or TTL markers mid-session, make sure static prefixes clear each provider's minimum, and show `cache_read / total_input` hit ratios in `hc-hooks stats`.
