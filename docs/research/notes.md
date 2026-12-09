# Research notes

Start with a tracked fixture and one question. Record the revision, the test conditions, the results and the next decision, so another contributor can reproduce the run.

The existing hook and relay benchmarks cover tool-output compaction. Skill retrieval and long-session checkpoints are separate experiments and both are still open. [Existing measurements and protocol](../benchmarks/evaluation.md)

---

## Skills and retrieval

Can an on-demand selector surface the skills a task needs without increasing the cost of solving it? The MCP server already provides lexical (BM25) search with `skill_search` and on-demand loading with `skill_open`. The open question is whether expanding explicit dependencies on top of it helps when a task needs a skill whose description has little overlap with the prompt. Dependency expansion is not implemented yet. [Agent Skills specification](https://agentskills.io/specification)

### Prepare the fixtures

Create a small synthetic catalog in a temporary directory. Give each skill an ID, a description, and an instruction that the task verifier can observe. Describe explicit dependencies in a separate manifest. Include irrelevant skills and a few with similar wording so the search has to distinguish them. Keep the catalog and prompts outside the client’s default skill directories, then register the same fixture catalog in each arm through its designated discovery mechanism.

| Case | Example | What to verify |
| --- | --- | --- |
| One relevant skill | Fix a parser bug with a regression fixture format defined in one skill. | The agent adds the fixture in the required format and the test passes. |
| Independent skills | Change a CLI flag and update its documentation using two separate skills. | The CLI behavior and the documentation both pass their checks. |
| Explicit dependency | Generate an export that requires a schema defined in a second skill. Mention only the export in the prompt. | The export validates against the required schema, and the trace shows whether the dependency was found. |
| No relevant skill | Make a small edit whose instructions are already complete in the prompt. | The edit passes and the selector can return an empty result. |

Write at least two tasks per case type. Record each task’s required skill IDs and verifier before running it. Keep one task per type out of tuning. Use the expected IDs for scoring and for a manual diagnostic arm, where supplying them directly can show whether a failure came from retrieval or from following the instructions.

### Run the comparison

1. Start with one client and model. Pin the workspace revision, skill catalog, prompt, effort, permission settings, and time or turn limits.
2. Compare three arms in fresh sessions. Use the client’s native discovery, lexical retrieval over skill names and descriptions, and the same lexical retrieval with explicit dependency expansion. Cap selector results at the same delivered-text budget. Count coordinator prompts and dependency bodies in that budget. Record the native catalog size separately.
3. Run at least three repetitions per task and arm. Rotate arm order. Record what the client actually exposed and what the agent opened, including dependencies. Log cache counters and mark usage fields that the client omitted as unknown.
4. First check retrieval against the catalog labels with a local fixture. Run the agent comparison once the verifier and result logging work. Follow the repository rules for each client. [Repository instructions](../../AGENTS.md) · [Skill evaluation guidance](https://developers.openai.com/blog/eval-skills)

### Read the results

Report task passes, required skills retrieved, irrelevant skills exposed, correct empty results, and tokens spent on discovery and recovery. Include total provider-reported input and output, cache counters, extra calls, and wall time for each attempt. Keep prepared-text bytes separate from provider token counts.

Retain dependency expansion for a larger trial if it finds more required dependencies on held-out tasks within the same budget and preserves task success. If lexical search misses relevant skills, inspect those failures before adding embeddings or a reranker. A small pilot only tells you what to test next. Use a larger corpus before making a general performance claim.

---

## Context techniques

### Deferred tool definitions

Test whether deferred discovery reduces input while still finding rare tools. Give the agent a fixed catalog with plausible distractors and task prompts that each require a known tool. Compare a full catalog with deferred discovery while holding skill selection and tool-output compaction fixed. Check the selected tool and its arguments, then count discovery calls, cached input, and total usage. [Anthropic Tool Search](https://www.anthropic.com/research/advanced-tool-use) · [OpenAI prompt caching](https://developers.openai.com/api/docs/guides/prompt-caching)

### Long-session checkpoints

Test a scripted multi-turn task with known facts that the final step needs. Compare native history management with a checkpoint at a closed task boundary. Check whether the agent retains the relevant file revisions, exact commands, constraints, and unresolved work. Count the summary, rereads, lost cache reuse, and time to resume. Use deterministic tool-output folding as a reference when evaluating learned compression. [Compaction pipeline](../architecture/compaction-pipeline.md#cache-history-and-cost) · [CompactionBench](https://www.microsoft.com/en-us/research/publication/benchmarking-long-horizon-agent-context-compaction-with-compactionbench/) · [LLMLingua](https://arxiv.org/abs/2310.05736)

---

## Caveman comparison

Start with the [published benchmark results](../benchmarks/results.md) and their per-attempt data. For a new run, pin the client, model, effort, workspace, verifier, and versions of both projects. Compare native execution and equivalent tool-output integrations. When evaluating response skills, compare them separately and also measure any combined setup. Verify that the intended wrapper and recovery path were active and report the observed transformation counts. Compare input, output, cache usage, latency, and retries per task, alongside exact passes and failures. [Benchmark overview](../benchmarks/results.md) · [Benchmark protocol](../benchmarks/evaluation.md#benchmark-protocol)

---

## Record a run

Keep the fixture revision, prompts, verifier, command lines, arm order, and per-attempt data together. Record the platform and client versions when they affect reproduction. Publish repo-relative paths and synthetic inputs so someone else can use the record without your local catalog or state.

Close each run with the question it answered, the evidence behind the decision, and one follow-up experiment. If a run stopped early or a field was unavailable, record where and why.

For a deeper survey of provider-specific prefix/KV caching rules (Claude, OpenAI, Gemini) and 2025–2026 cache-aware compaction papers, see [Prompt compaction and provider cache research](cache-and-compaction.md).
