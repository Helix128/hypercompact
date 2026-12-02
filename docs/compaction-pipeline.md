# Shared compaction pipeline

The shared design governs selection, recovery and measurement. Providers retain their own transport, permission model and history format. `hc-hooks` applies deterministic, reversible compaction to eligible outputs for Claude Code, Codex CLI and Antigravity (`agy`); `hc-proxy` provides the Codex Responses API relay. The Claude Messages API client described in older drafts is not part of this repository. [Hooks CLI](hooks-cli.md) · [Codex usage](codex-usage.md) · [Codex design](codex-compaction.md)

## Process a tool result

1. Pin the client, version, model, effort, catalog, writer and native compaction policy. Start a new model or unknown schema in observe mode.
2. Prepare context at the source. Resolve existing skills on demand. Prefer literal search results with the file version and surrounding lines.
3. Attribute the result to the tool that produced it. Check completeness, permissions, content shape, ordering and any previous decision for that ID. Tool output remains tool data even when the API carries it in a user message.
4. Generate candidates from the original. Reject any candidate that drops protected evidence. Include the annotation in byte and token estimates. Approval depends on total task quality and cost.
5. Commit originals and the exact views before showing an omission marker. Handle parallel results as a batch. Preserve the prior representation on replays and permit literal recovery through the client’s normal permissions.
6. Continue with the provider’s native history and caching rules. Recognize only tested compaction boundaries. Keep a clean session as the recovery path when persisted state is lost.
7. Record coverage, usage, retries, recoveries and task results. Disable a family when the agent cannot recover its evidence. Keep previously committed representations available.

## Pick a view by purpose

| Input | Candidate and invariant |
| --- | --- |
| Repeated progress in a known build | Fold identical contiguous progress and keep its first and last occurrence. Preserve all diagnostics. |
| Test report | Retain failures, relevant skips, full names and verified totals. A complete inventory may require the literal report. |
| Uniform structured data | Test minified JSON or header-and-rows encoding. Verify types, precision, escaping, order and model interpretation. |
| Code search | Deliver exact ranges, symbols, file revision and context. Let the caller expand them. Keep edit anchors and full diffs literal when required. |
| Long auxiliary prose | Compare extractive evidence with summaries that cite recoverable originals. Preserve units, negations, requirements and unresolved facts. |
| Live control, partial streams, signatures, unknown shapes | Preserve the native representation. |
| History near its effective context limit | Use the provider’s native compaction. Evaluate explicit checkpoints at closed task boundaries while preserving open tool groups. |

## Cache, history and cost

The local artifact store permits byte recovery. The provider cache reuses a matching prefix. Native history carries its own reasoning and compaction objects. A local hash hit does not imply a provider cache hit. Model-generated state can depend on earlier content even if an outside system cannot inspect it. [OpenAI prefix guidance](https://developers.openai.com/api/docs/guides/keep-prefix-unchanged) · [Claude preserved thinking](https://platform.claude.com/docs/en/build-with-claude/preserved-thinking)

Estimate headroom using current context, the expected next tool group and any reserved output or reasoning. Charge summary generation, cache rewrites and re-reading against the expected savings. An explicit checkpoint needs the current goal, literal constraints, decisions, file versions, test outcomes, outstanding work and links to original evidence. When files change, recover the historical text for evidence and read the current version before editing. [CompactionBench](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/) · [Evaluation protocol](compaction-evaluation.md)
