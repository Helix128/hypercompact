# Claude integration design

Hypercompact compacts eligible Claude Code hook output through `hypercomp`; it does not provide a Messages API client. The [reference](../reference/claude-hooks.md) documents the implemented hook contract, and the [usage guide](../guides/claude.md) covers installation, recovery and the local smoke test.

---

## Surfaces and thinking

| Surface | Treatment |
| --- | --- |
| Claude Code | Use the native `PostToolUse` hook and return `updatedToolOutput` in the tool’s original shape. `additionalContext` adds text. Fold markers carry 12-hex recovery IDs and, for known non-zero codes, `exit=N`. `PostToolUseFailure` records `Bash` exit codes, and `PostCompact` restates them next to recoverable references. For MCP tools, Hypercompact also returns `updatedToolOutput`, not `updatedMCPToolOutput`. Native authentication and managed settings apply. Native telemetry may have already observed the original. [Hook contract](https://code.claude.com/docs/en/hooks#posttooluse) |
| First-party Messages | Project the first successful string `tool_result` for an attributed local call before sending it to `/v1/messages`. Keep result order and IDs. The caller owns tool execution and the full transcript. [Handling tool calls](https://platform.claude.com/docs/en/agents-and-tools/tool-use/handle-tool-calls) |
| Thinking | Echo assistant blocks as received, including empty signed thinking, redacted thinking and tool calls. Model families with preserved thinking bind blocks to their original prefix. [Thinking and tools](https://platform.claude.com/docs/en/build-with-claude/thinking-tool-workflows) · [Prefix checks](https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/prefix-checks) |

---

## Model profiles

These documented first-party cache limits and rates use the December 1, 2026 snapshot. Benchmark each exact model separately, with the same effort throughout each pair. [Cache and pricing](https://platform.claude.com/docs/en/build-with-claude/prompt-caching) · [Thinking support](https://platform.claude.com/docs/en/build-with-claude/extended-thinking)

| Model | Minimum cacheable prefix | Thinking and pricing notes |
| --- | --- | --- |
| Opus 5.5 | 512 tokens | Preserved thinking. Cache reads at 0.05× standard input. |
| Sonnet 5.5 | 512 tokens | Preserved thinking. Cache reads at 0.05×. `between_tools` permits a narrower effort range. [Migration guide](https://platform.claude.com/docs/en/models/sonnet-5-5/migration-guide) |
| Haiku 5.5 | 512 tokens | Preserved thinking. Cache reads at 0.1×. Pricing changes above 100,000 input tokens, including reads and writes. [Pricing](https://platform.claude.com/docs/en/about-claude/pricing) |
| Opus 4.6 | 4,096 tokens | Adaptive thinking. Manual thinking budgets are deprecated. |
| Sonnet 4.6 | 1,024 tokens | Adaptive thinking. A stable 2,000-token prefix offers a useful contrast with Opus 4.6. |
| Haiku 4.5 | 4,096 tokens | Manual thinking when configured. Use the dated model ID for attribution. |

---

## Caching and long sessions

- Keep tools and system stable. Automatic cache placement favors growing conversations. Explicit placement favors a shared static prefix. The limit is four breakpoints including automatic placement. The lookback checks 20 positions including the current one and needs a previous write. An experiment should exercise both 19 and 20 added blocks. [Prompt caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)
- Five-minute writes cost 1.25× base input and one-hour writes cost 2×. Select a TTL by observed reuse and the model’s read rate. With a 0.1× read, a write followed by one reuse costs 1.35× for five minutes or 2.10× for one hour. Two ordinary requests would cost 2× for the same prefix. [Prompt caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)
- Claude Code owns its native compaction. The hook counts exposed boundaries. For a Messages application, test on-demand signed compaction, retained thinking, threshold compaction and subsequent compacted windows as separate cases. Count each `usage.iterations` entry once. [Claude Code context management](https://code.claude.com/docs/en/how-claude-code-works) · [On-demand compaction](https://platform.claude.com/docs/en/build-with-claude/compaction-on-demand) · [Preserved thinking](https://platform.claude.com/docs/en/build-with-claude/compaction-thinking-blocks) · [Threshold compaction](https://platform.claude.com/docs/en/build-with-claude/compaction-threshold)
- Server-side clearing is a separate experiment. Protect tools that hold pending evidence and set a minimum amount to clear. Account for the cache rewrite and extra reads. Compare Tool Search and Programmatic Tool Calling separately for larger catalogs and aggregate workloads. [Context editing](https://platform.claude.com/docs/en/build-with-claude/context-editing) · [Advanced tool use](https://www.anthropic.com/research/advanced-tool-use)
