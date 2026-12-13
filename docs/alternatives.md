# Choosing a tool for context management

[Hypercompact](../README.md) · [Documentation](README.md) · [Setup](guides/setup.md)

Start with the bottleneck you can reproduce. Compare the same task, model, and tool output across configurations. Enable one command wrapper at a time so that each result has a clear source.

| If you need to… | Start with | What to test |
| --- | --- | --- |
| Filter common terminal commands and track savings by command | [RTK](https://github.com/rtk-ai/rtk) | Run your most frequent build and Git commands and inspect `rtk gain`. |
| Shorten both agent replies and tool output | [Caveman](https://github.com/JuliusBrussee/caveman) | Compare its response styles and shrink hook on a task with strict formatting requirements. |
| Compress prompts inside an application you control | [Microsoft LLMLingua](https://github.com/microsoft/LLMLingua) | Measure inference overhead and retention of details in the compressed prompt. |
| Retrieve exact lines from a previous test run inside a coding session | [Hypercompact](guides/setup.md#how-recovery-works) | Change the working tree after a failure and recover the original lines without rerunning the command. |

For a related approach, [Context Mode](https://github.com/mksglu/context-mode) runs tools in a sandbox and indexes output for search. It uses the [Elastic License 2.0](https://github.com/mksglu/context-mode/blob/main/LICENSE), so we list it separately from the open-source options above.

## Compare outcomes

Track task success, the cost of reading results again, elapsed time, and the original evidence recovered. A smaller result can still cost more if the agent repeats the task. The [historical comparisons with Caveman](benchmarks/results.md#tool-output-compaction-december-2-2026-vs-caveman) use earlier versions. We have no matched current-release ranking across these projects.
