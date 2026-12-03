# Prompt Compaction & Provider Cache Research

Long-running coding agents pay twice for context: once in raw input tokens and again when history edits invalidate a provider's prefix/KV cache. This note summarizes provider-specific caching rules and recent (2025–2026) research on cache-aware compaction.

## Provider Caching Mechanics

| Provider | Trigger & Granularity | Minimum Floor | Write vs. Read Economics | Primary Cache-Busters |
| --- | --- | --- | --- | --- |
| **Anthropic Claude** | Explicit breakpoints (up to 4) + automatic top-level `cache_control` | 512 tokens (Claude 5.5) | 5m TTL: `1.25x` write, `0.05x–0.1x` read (breaks even on read #1); 1h TTL: `2x` write (breaks even in ~2 reads) | Mutating `tools` -> `system` -> `messages` prefix; toggling 5m/1h TTL mid-session; timestamps/whitespace before breakpoints |
| **OpenAI GPT / Codex** | Automatic prefix caching | 1,024 tokens (+128-token blocks on block-aligned models) | ~50%+ read discount; 5–10m inactivity TTL (up to 1h off-peak) | Reordering tool JSON schemas; dynamic metadata near Token 0; static prefix hovering near 1,024 tokens |
| **Google Gemini** | Implicit prefix caching + explicit `caches.create()` | 2,048 (2.5) to 4,096 (Gemini 4) tokens | Up to 95% read discount; rolling in-memory TTL up to 24h | Changing `thinking_level` / thinking budget; toggling `response_schema` (JSON mode); reordering non-deferred tools |

### Provider-Specific Optimization Rules

1. **Anthropic Claude:**
   - Keep the strict prefix hierarchy immutable: `tools` → `system` → append-only `messages`.
   - Pick one TTL (`5m` for interactive loops, `1h` for sparse/background tasks) and never toggle it mid-session.
   - Monitor `cache_read_input_tokens` vs. `cache_creation_input_tokens` on every turn; a sudden `0` read indicates a mutated prefix.
2. **OpenAI / Codex:**
   - Pad static instructions + tool schemas safely past **1,152–1,280 tokens** so minor variations never drop below the 1,024-token floor.
   - Freeze tool array ordering and JSON key serialization across turns.
   - Push all volatile fields (timestamps, turn counters, user query) to the tail of the prompt.
3. **Google Gemini:**
   - Use deferred tool loading (`defer_loading: true` / `tool_search`) for large tool catalogs so the static prefix stays small and stable.
   - Keep `system_instruction`, `generation_config`, `thinking_level`, and `response_schema` constant within a cached session.
   - Cluster requests sharing a prefix close together in time to avoid rolling in-memory eviction.

## Key Research Papers (2025–2026)

- **Cache-Aware Prompt Compression (CAPC)** — *Song, Jul 2026* ([arXiv](https://arxiv.org/abs/2607.12161v5) / two-tier API cost model): Proves that query-aware text compressors invalidate prefix caches on every turn, often *increasing* total API bills. Proposes query-agnostic compression combined with explicit cache-control breakpoints and tier-preserving compression ratios.
- **Cache Engineering for Agents (AKV)** — *Fu et al., Oct 2026*: Shows that rewriting text history forces expensive server-side re-prefills, and introduces explicit KV operations (`drop`, `repos`) in a stateful serving engine to preserve cache reuse across tool loops.
- **Practical Online KV Cache Compaction for LLM Agents** — *Liu et al., Aug 2026*: Demonstrates the *delayed-utility* problem—evicting tokens immediately after a tool call harms later turns that need an overlooked detail. Boundary/proxy compaction shrinks KV footprint by ~80% while retaining accuracy.
- **StepKV: Step-Aware KV Cache Compression** — *Aug 2026*: Replaces flat token pruning with step-level retention units so early tool observations remain intact for downstream reasoning continuity.
- **ReCAP: Persistent Context Graphs** — *Yang et al., Sep 2026*: Replaces costly LLM-based summarization with a persistent dependency graph of message importance, cutting compaction latency by ~95%.
- **SealKV & Contexture** — *Nov–Dec 2026*: Co-designs low-bit trellis-coded KV quantization (`SealKV`, up to 6.6× memory reduction) and multi-tenant runtime eviction (`Contexture`) at the serving layer.
- **Foundations already tracked:** *Token Reduction Is Not Cost Reduction*, *Context Has a Price*, *CompactionBench*, *The Complexity Trap*, and *LLMLingua* (see [Evaluating compaction](compaction-evaluation.md#related-research)).

## Design Implications for Hypercompact

1. **Ingestion-time folding beats retroactive rewriting:** Compacting tool output *before* it enters the message array (via `hc-hooks`) keeps every prior turn byte-identical, preserving Token-0 prefix caches across Anthropic, OpenAI, and Gemini.
2. **Lossless recovery solves delayed utility:** Saving the exact original on disk (`hc-hooks show --lines`) eliminates the failure mode identified by Liu et al. and *StepKV*—the model never loses an early observation permanently, and only pays to inspect lines it later needs.
3. **Selective failing-test compaction:** Folding `PASSED` / `... ok` lines even when a test suite exits non-zero cuts noise without hiding failures or stacktraces, closing the gap on debug loops while staying deterministic.
4. **Next-stage `hc-proxy` cache optimizations:** Canonicalize tool-definition JSON key order, avoid mutating `thinking_level` / `response_schema` / TTL markers mid-session, ensure static prefixes clear each provider's minimum token floor, and surface `cache_read / total_input` hit ratios in `hc-hooks stats`.
