# Hypercompact Documentation

The documentation is organized into five layers by audience and stability:

| Layer | Purpose | Documents |
| --- | --- | --- |
| **Guides** (`guides/`) | Everyday setup and client workflows | [Claude Code](guides/claude.md) · [Codex CLI](guides/codex.md) |
| **Reference** (`reference/`) | Exact shipped CLI, hook, and relay contracts | [Hooks CLI](reference/hooks-cli.md) · [Codex Responses API relay](reference/proxy.md) · [Claude Code hook contract](reference/claude-hooks.md) |
| **Architecture** (`architecture/`) | System boundaries, pipeline, and adoption decisions | [System architecture](../ARCHITECTURE.md) · [Compaction pipeline](architecture/compaction-pipeline.md) · [Context router & adoption status](architecture/context-router.md) · [Claude integration design](architecture/claude-integration.md) · [Codex transport design](architecture/codex-transport.md) |
| **Benchmarks** (`benchmarks/`) | Empirical results, protocols, and raw run data | [Benchmark results](benchmarks/results.md) · [Evaluation protocol](benchmarks/evaluation.md) |
| **Research** (`research/`) | Experimental evidence and literature surveys | [Context representation routing](research/context-routing.md) · [Prompt compaction & provider cache research](research/cache-and-compaction.md) · [Research notes](research/notes.md) |

See also: [README](../README.md) · [Contributing](../CONTRIBUTING.md) · [Security](../SECURITY.md) · [License](../LICENSE)
