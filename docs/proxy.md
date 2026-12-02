# hc-proxy v1 roadmap

This document records implemented behavior and remaining release work for the Codex relay. The first phase supports Codex CLI and the Responses API. The [transport smoke](codex-compaction.md#transport-smoke-test) checks HTTP and SSE against a simulated provider; [Codex usage](codex-usage.md) covers the CLI. There is no separate Claude Messages API client.

## Commands

| Status | Command | Contract |
| --- | --- | --- |
| Implemented | `hc-proxy doctor [codex]` | Inspect Codex CLI, auth, and hook support. |
| Implemented | `hc-proxy run codex [--profile native|api] [--mode observe|compact] [--model MODEL] [--session ID] [--upstream URL] [--api-key-env VAR] [--] [args...]` | Native profile launches Codex unchanged. API profile starts a private ephemeral relay for the Responses API. |
| Implemented | `hc-proxy show ID [--lines FIRST:LAST] [--session ID]` | Recover original output from local session state. |
| Implemented | `hc-proxy stats [--session ID]` | Show local session counters. |
| Implemented | `hc-proxy report [--session ID]` | Report a stored session or parse Responses usage from stdin. |
| Not implemented | `hc-proxy hook codex` | Hook input is handled by `hc-hooks`, not this CLI. |
| Not implemented | `hc-proxy compact --format FORMAT` | Compaction is performed by the relay for attributed Responses outputs. |

## Transport

The relay forwards HTTP/SSE through an explicitly configured Responses provider. It strips hop-by-hop headers and uses a random local bearer token. It binds to `127.0.0.1` on an ephemeral port, defaults upstream to `https://api.openai.com/v1`, permits plain HTTP only for loopback destinations, and does not follow redirects. The accepted routes are `POST /v1/responses` and `POST /v1/responses/compact`; other routes are rejected. WebSocket support is not implemented. [Codex configuration](https://learn.chatgpt.com/docs/config-file/config-reference) · [Responses](https://developers.openai.com/api/reference/resources/responses/methods/create)

The relay handles both supported routes. Its request inspection and transformation limits are enforced in code; state loss, model mismatch, and divergent transformed history fail locally with HTTP 409. [Codex field policy](codex-compaction.md#request-policy)

Keep Codex subscription authentication with the official client. Hook-based command compaction is a separate integration provided by `hc-hooks`. [Codex hooks](hooks-cli.md)

## State, credentials and recovery

- Persist a versioned manifest with writer, scope, expiration and immutable decisions. Publish originals and views atomically before showing an omission. Record literal decisions as well. Require the previous profile and state to resume a transformed history.
- Use a private directory with 0700 permissions and 0600 files or equivalent ACLs. Validate ownership and paths, reject symlinks and traversal, and use opaque IDs with at least 128 bits of entropy. Lock each session exclusively.
- Proposed retention is 24 hours after closure, with a 64 MiB per-session quota and cleanup on start and close. Preserve active originals and use literal output when new original storage would exceed the cap.
- Keep credentials out of process arguments and reports. Use the user’s own API account and official authentication paths. Verify publisher terms and administered settings before release. The project’s Antigravity restriction applies. [Repository policy](../AGENTS.md) · [OpenAI services agreement](https://openai.com/policies/services-agreement/) · [OpenAI terms](https://openai.com/policies/terms-of-use/)
- Recovery may contain sensitive material. Reports keep counts and timestamps and stay local by default. If required recovery state disappears, use a clean native session.

## Evaluation

Start with 24 reproducible tasks across six groups: logs, structured data, code search, tools and skills, long sessions, and controls with no eligible content. Hold out at least one task per group. Use three repetitions per pair. Compare baseline, passthrough, compaction, Caveman Ultra and Caveman Wrap where compatible, up to 360 initial task runs. Each additional arm adds 72 runs. Separate cold and warm caches and fix the model, effort, permissions and budget. [Benchmark protocol](compaction-evaluation.md)

| Gate | Proposed release criterion |
| --- | --- |
| Protocol | All fixtures pass. Exercise live tools, interruption and supported resumption. |
| Evidence | Every transformed original is recoverable and exact. Preserve all critical diagnostics. |
| Quality | Zero critical regressions and zero confirmed new holdout failures. Publish paired task success and uncertainty. |
| Savings | Target at least 10% median total-token reduction in eligible tasks and at most 2% median regression in controls. Report actual usage, cache and cost per solved task. |
| Latency | Plan for replay overhead at p95 of at most 25 ms for gateway and 75 ms for hook. Target at most 5% median slowdown on eligible live tasks. |
| Isolation | Verify protection against cross-session access, untrusted requests, repeated upstream attempts, exposed keys and sandbox changes. |
| Caveman | Claim improvement only in a matched client, version, mode and corpus. Report any incremental effect of combining them. |

## Implementation and verification

1. Reproduce the existing transport smoke. Add observed gateway mode with errors, streaming, cancellation and live first-party API verification.
2. Integrate projection, retention, strict parser, atomic storage and recovery. Exercise bytes, encoding, boundaries, concurrent calls and malformed content.
3. Verify real CLI behavior for error statuses, reconnects, native compact, permissions and rollback. Test local HTTP for redirects, limits, ping intervals, truncated streams and upstream cancellation.
4. Complete the benchmark and publish per-client coverage. Release tested hooks and supported platforms after verification. Linux x86-64 and WSL2 are the initial targets.
