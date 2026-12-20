# Hypercompact documentation

[Hypercompact](../README.md) · [HyperAI](../README.md#hyperai) · [Alternatives](alternatives.md)

Start with [setup and recovery](guides/setup.md). For a local check without model calls, [run the recovery benchmark](guides/setup.md#reproduce-the-local-benchmark).

## Guides

Day-to-day setup, recovery commands, and local verification for each client:

- [Antigravity](guides/setup.md#antigravity)
- [Claude Code](guides/claude.md)
- [Codex CLI](guides/codex.md)
- [OpenCode](guides/opencode.md) (session note retry, tool-event guard)

## Reference

Exact CLI flags, hook events, and relay contracts:

- [Hooks CLI](reference/hooks-cli.md)
- [Codex Responses API relay](reference/proxy.md)
- [Claude Code hook contract](reference/claude-hooks.md)

## Architecture

Package boundaries, projection pipeline, and adoption gates:

- [System architecture](../ARCHITECTURE.md)
- [Compaction pipeline](architecture/compaction-pipeline.md)
- [Context router & adoption status](architecture/context-router.md)
- [Claude integration design](architecture/claude-integration.md)
- [Codex transport design](architecture/codex-transport.md)

## Benchmarks

Empirical measurements, protocols, and raw run archives:

- [Benchmark results](benchmarks/results.md)
- [Evaluation protocol](benchmarks/evaluation.md)

## Research

Experiments and literature surveys behind the compaction and caching design:

- [Context representation routing](research/context-routing.md)
- [Prompt compaction & provider cache research](research/cache-and-compaction.md)
- [Research notes](research/notes.md)

Root files: [README](../README.md) · [Contributing](../CONTRIBUTING.md) · [Security](../SECURITY.md) · [License](../LICENSE)
