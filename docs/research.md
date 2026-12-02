# Research notes

## Skills and retrieval

Agent Skills support progressive disclosure through metadata and on-demand file reads. A local index can narrow which candidates enter the agent’s working context. Measure activation, task quality and tokens with and without the coordinator. [Agent Skills specification](https://agentskills.io/specification) · [OpenAI](https://learn.chatgpt.com/docs/build-skills) · [Anthropic](https://code.claude.com/docs/en/skills) · [Google](https://antigravity.google/docs/skills)

The December 1 inventory found 102 shared skill folders in WSL and 70 on Windows. Codex reported 103 and 78 enabled entries, respectively. WSL included ten `blender-*` and thirteen `threejs-*` skills. These counts describe the source catalog.

Use glTF, rendering, cross-discipline tasks and controls. Compare native discovery, lexical selection, and lexical selection plus explicit dependencies with the same budget. Use manual selection on a diagnostic subset, run at least three repetitions in fresh sessions and track the version, environment, cache, activation, observed usage and task result. Hold out some tasks from tuning. Keep the graph if it improves dependency recall under the same budget without harming quality. [Evaluating skills](https://developers.openai.com/blog/eval-skills)

## Context techniques

Anthropic documented an 85% reduction in an example involving tool definitions. Apply the finding to tool and MCP experiments and measure skill selection separately. OpenAI’s cache accounting makes billed input sensitive to cache class and TTL. LLMLingua reported up to 20× compression in evaluated datasets. Test agent-specific constraints, exact paths, commands and Spanish inputs before generalizing. [Anthropic tool search](https://www.anthropic.com/research/advanced-tool-use) · [OpenAI prompt caching](https://developers.openai.com/api/docs/guides/prompt-caching) · [LLMLingua](https://arxiv.org/abs/2310.05736)

Long sessions concentrate consumption. Measure summarization cost, latency, fidelity and lost cache reuse in actual agent workflows. [CompactionBench](https://www.microsoft.com/en-us/research/wp-content/uploads/2026/10/CompactionBench_preprint.pdf)

## Caveman comparison

Fix the agent, model, effort, workspace, verifier and Caveman version. Compare native execution, Caveman Ultra, Hypercompact, and both combined. Include Caveman Wrap when testing output compaction rather than response style alone. Measure actual input, output, cached usage, latency and additional calls. Include the cost of retries and selection. Report results by task and client, and label prepared text sizes by their unit. [Benchmark protocol](compaction-evaluation.md)
