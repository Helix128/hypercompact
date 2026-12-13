# Claude integration design

Hypercompact shortens eligible Claude Code hook output through `hypercomp`. It does not include a Messages API client. The [reference](../reference/claude-hooks.md) documents the hook contract as implemented, and the [usage guide](../guides/claude.md) covers installation, recovery and the local smoke test.

---

## Surfaces and thinking

| Surface | Treatment |
| --- | --- |
| Claude Code | `PostToolUse` returns `updatedToolOutput` in the original tool shape, including for supported MCP results. Fold markers carry 12-hex recovery IDs and report known non-zero exits as `exit=N`. `PostToolUseFailure` records reported Bash exit codes. The compaction resume `SessionStart` restores local references and exit codes via `additionalContext`. Claude Code keeps its own authentication and managed settings, and its telemetry may have already seen the original output. [Hook contract](https://code.claude.com/docs/en/hooks#posttooluse) |
| First-party Messages | Projects the first successful string `tool_result` for an attributed local call before the caller sends it onward (planned; this repository ships no Messages API client). Result order and IDs are kept. The caller owns tool execution and the full transcript. [Handling tool calls](https://platform.claude.com/docs/en/agents-and-tools/tool-use/handle-tool-calls) |
| Thinking | Assistant blocks are echoed as received, including empty signed thinking, redacted thinking and tool calls. Model families with preserved thinking bind blocks to their original prefix. [Thinking and tools](https://platform.claude.com/docs/en/build-with-claude/thinking-tool-workflows) · [Prefix checks](https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/prefix-checks) |

---

## Model profiles

The cache limits and rates below are the documented first-party values as of December 1, 2026. Benchmark each exact model separately, and keep the effort setting the same within each pair of runs. [Cache and pricing](https://platform.claude.com/docs/en/build-with-claude/prompt-caching) · [Thinking support](https://platform.claude.com/docs/en/build-with-claude/extended-thinking)

| Model | Minimum cacheable prefix | Thinking and pricing notes |
| --- | --- | --- |
| Opus 5.5 | 512 tokens | Preserved thinking. Cache reads at 0.05× standard input. |
| Sonnet 5.5 | 512 tokens | Preserved thinking. Cache reads at 0.05×. `between_tools` permits a narrower effort range. [Migration guide](https://platform.claude.com/docs/en/models/sonnet-5-5/migration-guide) |
| Haiku 5.5 | 512 tokens | Preserved thinking. Cache reads at 0.1×. Pricing changes above 100,000 input tokens, including reads and writes. [Pricing](https://platform.claude.com/docs/en/about-claude/pricing) |
| Opus 4.6 | 4,096 tokens | Adaptive thinking. Manual thinking budgets are deprecated. |
| Sonnet 4.6 | 1,024 tokens | Adaptive thinking. A stable 2,000-token prefix is a useful contrast with Opus 4.6. |
| Haiku 4.5 | 4,096 tokens | Manual thinking when configured. Use the dated model ID for attribution. |

---

## Caching and long sessions

- Keep tools and system stable. Automatic cache placement suits growing conversations, and explicit placement suits a shared static prefix. The limit is four breakpoints, counting automatic placement. The lookback checks 20 positions including the current one and needs a previous write, so an experiment should try both 19 and 20 added blocks. [Prompt caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)
- Five-minute writes cost 1.25× base input and one-hour writes cost 2×. Pick the TTL from observed reuse and the model's read rate. With a 0.1× read, a write followed by one reuse costs 1.35× for five minutes or 2.10× for one hour. Two ordinary uncached requests would cost 2× for the same prefix. [Prompt caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)
- Claude Code owns native compaction. `PreCompact` provides plain-text summary guidance, `PostCompact` records the event, and `SessionStart` with `source: compact` restores bounded local evidence. For a Messages application, test on-demand signed compaction, retained thinking, threshold compaction and later compacted windows as separate cases, and count each `usage.iterations` entry once. [Claude Code context management](https://code.claude.com/docs/en/how-claude-code-works) · [On-demand compaction](https://platform.claude.com/docs/en/build-with-claude/compaction-on-demand) · [Preserved thinking](https://platform.claude.com/docs/en/build-with-claude/compaction-thinking-blocks) · [Threshold compaction](https://platform.claude.com/docs/en/build-with-claude/compaction-threshold)
- Server-side clearing is a separate experiment. Protect tools that hold pending evidence, set a minimum amount to clear, and account for the cache rewrite and extra reads. Compare Tool Search and Programmatic Tool Calling separately, for larger catalogs and aggregate workloads. [Context editing](https://platform.claude.com/docs/en/build-with-claude/context-editing) · [Advanced tool use](https://www.anthropic.com/research/advanced-tool-use)
