# Shared compaction pipeline

Tool output from builds, tests and searches is often long and mostly repetitive. `hypercomp` shortens eligible output when Claude Code, Codex CLI and Antigravity run their installed hooks, and `hypercomp proxy` does the same for eligible tool results in Codex Responses API requests. The entry points differ, but both save the original before showing a compact view, and the clients and providers keep their own permission and history rules. See [hook setup](../reference/hooks-cli.md) and the [relay reference](../reference/proxy.md).

## How a tool result flows

```mermaid
flowchart TD
    In["Raw tool output"] --> Gate{"Eligible size, UTF-8,\nno interactive/raw flags?"}
    Gate -- "No" --> Keep["Return literal output"]
    Gate -- "Yes" --> Cand["Generate views\n(legacy fold or codec/v1/*)"]
    Cand --> Inv{"VerifyProtectedInvariants\nand savings >= 512 B & 20%?"}
    Inv -- "No" --> Keep
    Inv -- "Yes" --> Store["Persist original + decision\nbefore returning"]
    Store --> View["Return compact view\n+ recovery pointer"]
```

1. Pin the environment. Record the client, version, model, effort, catalog, writer and native compaction policy. A new model or unknown schema starts in observe mode.
2. Attribute the output. Check completeness, permissions, content shape, ordering and any earlier decision for that call ID. Tool output stays tool data even when an API carries it inside a user message.
3. Generate and verify candidates. Reject any view that drops protected evidence (exit codes, errors, warnings, paths, line numbers, negations, assertions or contracts), and count any marker or dictionary overhead in the token estimates.
4. Commit before presenting. Save the original and the exact view on disk before returning an omission marker. Parallel calls are handled as a batch, earlier views are preserved on replay, and literal recovery goes through the client's normal permissions.
5. Respect native history and caching. Recognize only tested compaction boundaries, fall back to a clean session if persisted state is lost, and disable a representation family if agents fail to recover its evidence.

## Choosing a view by output shape

Each kind of output is risky to shorten in a different way:

- Repeated build progress: identical contiguous progress lines fold to the first and last occurrence, and every diagnostic stays.
- Successful persistent-effect commands (installs, builds, `git add`/`commit`; all four clients, off in the experimental router): one status line plus a recovery pointer, keeping diagnostic, exit-status and final summary lines. The effect is on disk and the original stays recoverable. If that view is not clearly smaller or fails `VerifyProtectedInvariants`, the regular fold applies.
- Exit status: compacted views of known non-zero exits include `exit=N`. Codes of 128 and above carry a partial-output warning. After native compaction, `SessionStart` can restore recent local references and non-zero exits.
- Test reports: `codec/v1/passing-groups` groups identifiers in complete successful pytest and Vitest suites while preserving order, multiplicity and totals. Mixed or failed reports keep their existing failure-aware path. A later identical passing report can refer to prior evidence in the same session when the repeat cost estimate favors it.
- Uniform structured data: `codec/v1/json-columns` preserves ordered keys, values and types for eligible homogeneous arrays. The experimental router also considers table/schema factoring (`codec/v1/table-schema`).
- Code search: exact line ranges, symbols, file paths and surrounding context (`codec/v1/search-grouped` or `hypercomp around`). Edit anchors and full diffs stay literal.
- Live controls, partial streams, signatures and unknown shapes: left untouched as literal text.
- History near the context limit: the provider's native compaction handles truncation. Explicit anchored checkpoints (`PlanPressureAndCheckpoint`) are evaluated only at closed task boundaries, without splitting open tool groups.

## Cache, history, and cost

> [!IMPORTANT]
> A local store hit is not a provider cache hit. Saving an original artifact locally lets the client recover bytes without re-running commands. A provider's prompt cache only reuses an unchanged prefix of tokens, so changing an earlier turn breaks that prefix and forces the provider to re-read history at uncached input rates.

Estimate remaining headroom from the current context, the next tool group and the reserved output or reasoning tokens, and charge summary generation, cache rewrites and re-reading against the expected savings. An anchored checkpoint needs the user goal, literal constraints, verified decisions, file versions, negative evidence and the next step, and any file edit should still read the current file version first. See [OpenAI prefix guidance](https://developers.openai.com/api/docs/guides/keep-prefix-unchanged), [Claude preserved thinking](https://platform.claude.com/docs/en/build-with-claude/preserved-thinking), [CompactionBench](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/), and [evaluation protocol](../benchmarks/evaluation.md).
