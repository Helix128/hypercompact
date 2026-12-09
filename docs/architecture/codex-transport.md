# Codex transport and compaction

> [!NOTE]
> This page mixes what has been tested (the transport smoke test) with what is planned (request policy, candidate techniques). Anything described as proposed or planned is not shipped yet.

The relay sits between Codex CLI and the Responses API. Its job is to forward requests untouched unless it can safely shorten a recognized tool result, and to keep enough state to recover the original.

---

## Transport smoke test

```sh
python3 tests/codex_transport_smoke.py
```

Under Codex CLI 0.172.0 on Linux x86-64, the CLI sent three unmodified `POST /v1/responses` requests through a local relay to a simulated provider. It consumed SSE, ran two shell calls, and replayed the earlier tool result as a string in the last request. The fixture used fake credentials and synthetic usage. Testing against the live official API, and production compaction, are still planned. [Smoke fixture](../../tests/codex_transport_smoke.py) · [Responses API](https://developers.openai.com/api/reference/resources/responses/methods/create)

---

## Profile and cache behavior

The proposed gateway talks to an explicitly configured provider in a supported API-key flow. Native subscription sessions keep their original connection and authentication. Tests should pin the CLI version and transport.

Cache behavior depends on the model. GPT-5.4 and earlier have model-specific cache minimums and lifetime options. GPT-5.6 and later support the newer documented cache interface, including a 1,024-token minimum and 30-minute or 12-hour writes where available. GPT-6.2 Astra and Sol can append request-scoped `instructions` after the input and have a documented 0.05× cache-read rate. Compare each model at the same effort and provider configuration. [Prompt caching](https://developers.openai.com/api/docs/guides/prompt-caching) · [Prefix continuity](https://developers.openai.com/api/docs/guides/keep-prefix-unchanged) · [Astra](https://developers.openai.com/api/docs/models/gpt-6.2-astra) · [Sol](https://developers.openai.com/api/docs/models/gpt-6.2-sol)

---

## Request policy

| Surface | Planned action |
| --- | --- |
| Initial instructions, user messages, models, tools, arguments, approvals and schemas | Forward literally. Source-side discovery and response style are evaluated separately. |
| New string `function_call_output.output` | Project only a recognized result from an attributed local command, and record the decision before forwarding. |
| Previous outcomes, parallel results and retries | Replay the exact prior view. Publish parallel decisions atomically, and keep order, identities and output metadata. |
| Server-managed histories and opaque items | Leave unsupported flows alone. For a session that was transformed earlier, verify the history before forwarding. |
| `/v1/responses/compact` and `context_management` | Use the native boundary and keep the complete returned window. Reapply already-committed projections to its input when necessary. |
| SSE, cancellation, errors and auxiliary routes | Forward through the documented transport. Record supported counters and tool attribution without changing events. |
| Partial or interactive process output, unknown tools, MCP, images and shell output truncated by the client | Keep the payload as is. Recovery returns only the bytes originally seen. |

Opaque reasoning and signatures stay intact, because rewriting old results can invalidate both cached input and later reasoning. A session whose history has diverged fails locally instead of being forwarded. [Prefix continuity](https://developers.openai.com/api/docs/guides/keep-prefix-unchanged) · [Native compaction](https://developers.openai.com/api/docs/guides/compaction) · [Codex tool context code](https://github.com/openai/codex/blob/main/codex-rs/core/src/tools/context.rs)

---

## Candidate techniques

These techniques are under consideration. None is implemented yet, and each needs validation before it ships.

| Technique | Candidate and validation |
| --- | --- |
| Log folding | Keep the first and last repeated progress line, the count and the original range. Leave diagnostics and unknown formats alone. |
| Verified test aggregation | Keep failures, meaningful skips, full names and validated totals. An exhaustive inventory retains the whole report. |
| Reversible structured data | Compare JSON minification, header-and-row representations and TOON. Protect duplicate keys, signed data, order, numeric precision and any required literal representation. [TOON format](https://github.com/toon-format/spec/blob/main/SPEC.md) |
| Deduplication | Deduplicate stored exact matches first. Only reference an earlier view when its anchor and scope are recoverable after any context boundary. |
| Progressive retrieval | Return literal code ranges and neighboring context, tied to file revision. Include a path to the full original. [RepoCoder](https://aclanthology.org/2023.emnlp-main.151/) · [CodeRAG-Bench](https://aclanthology.org/2025.findings-naacl.176/) |
| Task-aware extraction and summaries | Evaluate original passages and summaries with citations as separate experiments. Protect negations, named entities, edits and provenance. Charge the extra inference and recovery. [SWE-Pruner](https://arxiv.org/abs/2601.16746) · [RECOMP](https://proceedings.iclr.cc/paper_files/paper/2024/hash/bda88ed2892f5e61c9a9bf215c566913-Abstract-Conference.html) |
| Checkpoints | Use native compaction or an explicit closed-task checkpoint with outstanding requirements, exact references, evidence and decisions. [CompactionBench](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/) |
| Skills, Tool Search and output style | Run as source-side opt-in experiments. Skills retain required dependencies. Keep tool permissions and the literal output format of machine-readable calls. [SkillSeek](https://arxiv.org/abs/2609.38822) · [OpenAI Tool Search](https://developers.openai.com/api/docs/guides/tools-tool-search) · [ReWOO](https://arxiv.org/abs/2305.18323) |

For example, a view of 42 identical progress lines keeps the first and last line, reports the 40 omitted lines and gives the original ID and range. Recovery returns the exact bytes within the available original, and results already shown to the model keep their original representations. The engine starts from strict parsing, tests offsets and invariants, compares alternatives from the same source, and persists decisions transactionally. Command rules supplied by a repository cross a trust boundary. [RTK advisory](https://github.com/rtk-ai/rtk/security/advisories/GHSA-fvvm-949w-qj4w)

---

## Related evidence

- RTK provides output filters and SWE-agent studies tool interfaces for repository tasks. Both inform testable parsing and navigation. [RTK](https://github.com/rtk-ai/rtk/blob/develop/src/cmds/README.md) · [SWE-agent](https://proceedings.nips.cc/paper_files/paper/2024/hash/5a7c947568c1b1328ccc5230172e1e7c-Abstract-Conference.html)
- Observation masking, rewriting and cache loss need end-to-end comparisons. [Complexity Trap](https://arxiv.org/abs/2508.21433) · [AgentDiet](https://arxiv.org/abs/2509.23586) · [Physical Cost of Context](https://arxiv.org/abs/2610.34763)
- Learned pruning can favor particular tasks, formats and model access. The relay can evaluate text extraction. Techniques requiring model activations need an inference integration. [SWE-Pruner Pro](https://arxiv.org/abs/2607.18213) · [LongLLMLingua](https://aclanthology.org/2024.acl-long.91/) · [LLMLingua-2](https://aclanthology.org/2024.findings-acl.57/)
- Evaluations should include evidence in the middle of long inputs, cross-references and indirect queries. [Lost in the Middle](https://arxiv.org/abs/2307.03172) · [RULER](https://arxiv.org/abs/2404.06654) · [NoLiMa](https://proceedings.mlr.press/v267/modarressi25a.html)
- Closed-subtask folding and memory benchmarks inform checkpoint tests. [AgentFold](https://arxiv.org/abs/2510.24699) · [Context-Folding](https://arxiv.org/abs/2510.11967) · [ReSum](https://arxiv.org/abs/2509.13313) · [LongMemEval-V2](https://arxiv.org/abs/2605.12493)
- Latent and KV compression need a separate inference-level study. [LOHA](https://arxiv.org/abs/2609.31430) · [Gist Tokens](https://papers.neurips.cc/paper_files/paper/2023/hash/3d77c6dcc7f143aa2154e7f4d5e22d68-Abstract-Conference.html) · [Pitfalls of KV Cache Compression](https://aclanthology.org/2026.acl-long.1926/)

The planned implementation order is transparent transport, durable state, exact parsers and recovery, opt-in source and native hooks, then evaluation. The evaluation compares native execution, relay passthrough, compaction and equivalent tool-output approaches, and includes cache reads and writes, retries, recovery turns, latency and actual task success. [Gateway roadmap](../reference/proxy.md) · [Evaluation design](../benchmarks/evaluation.md)
