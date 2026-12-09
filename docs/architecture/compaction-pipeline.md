# Shared compaction pipeline

`hypercomp` compacts eligible tool output as Claude Code, Codex CLI, and Antigravity run their installed hooks. `hypercomp proxy` applies the same recovery model to eligible tool results in Codex Responses API requests. The entry points differ, but both save the original before presenting a compact view, and the clients and providers keep their own permission and history rules. See [hook setup](../reference/hooks-cli.md) and the [relay reference](../reference/proxy.md).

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

1. **Pin the environment.** Record the client, version, model, effort, catalog, writer, and native compaction policy. Start any new model or unknown schema in observe mode.
2. **Attribute the output.** Check completeness, permissions, content shape, ordering, and any previous decision for that call ID. Tool output stays tool data even when an API carries it inside a user message.
3. **Generate and verify candidates.** Reject any view that drops protected evidence (exit codes, errors, warnings, paths, line numbers, negations, assertions, or contracts), and charge any marker or dictionary overhead in token estimates.
4. **Commit before presenting.** Save the original and the exact view on disk before returning an omission marker. Handle parallel calls as a batch, preserve prior views on replay, and allow literal recovery through the client's normal permissions.
5. **Respect native history and caching.** Recognize only tested compaction boundaries, fall back to a clean session if persisted state is lost, and disable a representation family if agents fail to recover its evidence.

## Choosing a view by output shape

Each kind of output has different risks when shortened:

- **Repeated build progress:** Fold identical contiguous progress lines and keep the first and last occurrence while preserving every diagnostic.
- **Successful persistent-effect commands** (installs, builds, `git add`/`commit`; Claude Code `PostToolUse` only): One status line plus a recovery pointer, keeping diagnostic, exit-status and final summary lines. The effect is on disk and the original stays recoverable. If that view is not clearly smaller or fails `VerifyProtectedInvariants`, the regular fold applies.
- **Exit status:** When the hook knows a non-zero exit code, the view states `exit=N` (0 is omitted to save tokens), and codes of 128 and above note that the output may be partial. Native `PostCompact` restates the session's non-zero exits so a killed run is not summarized as confirmed.
- **Test reports:** Keep failures, relevant skips, full test names, and verified totals intact; when a task needs a complete inventory of passing tests, keep the literal output.
- **Uniform structured data:** Compare table/schema factoring (`codec/v1/table-schema`) against the literal payload and verify types, precision, escaping, key order, and model interpretation.
- **Code search:** Deliver exact line ranges, symbols, file paths, and surrounding context (`codec/v1/search-grouped` or `hypercomp around`), keeping edit anchors and full diffs literal.
- **Live controls, partial streams, signatures, and unknown shapes:** Leave them untouched as literal text.
- **History near the context limit:** Let the provider's native compaction handle history truncation, and evaluate explicit anchored checkpoints (`PlanPressureAndCheckpoint`) only at closed task boundaries without splitting open tool groups.

## Cache, history, and cost

> [!IMPORTANT]
> **A local store hit is not a provider cache hit.** Saving an original artifact locally lets the client recover bytes without re-running commands, whereas a provider's prompt cache only reuses an unchanged prefix of tokens. Changing an earlier turn breaks that prefix and forces the provider to re-read history at uncached input rates.

Always estimate remaining headroom from the current context, the next tool group, and reserved output or reasoning tokens, and charge summary generation, cache rewrites, and re-reading against expected savings. An anchored checkpoint needs the user goal, literal constraints, verified decisions, file versions, negative evidence, and next step, and any file edit should still read the current file version first. See [OpenAI prefix guidance](https://developers.openai.com/api/docs/guides/keep-prefix-unchanged), [Claude preserved thinking](https://platform.claude.com/docs/en/build-with-claude/preserved-thinking), [CompactionBench](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/), and [evaluation protocol](../benchmarks/evaluation.md).
