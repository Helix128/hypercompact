# hc-proxy v1 roadmap

This is the Codex gateway plan. The [transport smoke](codex-compaction.md#transport-smoke-test) proves HTTP and SSE against a simulated provider. The independently implemented Claude client has its own [usage guide](claude-usage.md).

## Proposed commands

| Command | Contract |
| --- | --- |
| `hc-proxy doctor codex` | Check CLI, platform, auth method, effective settings and access to recovery. |
| `hc-proxy run codex --profile native\|api --mode observe\|compact [--session ID] -- [args]` | Bind the session to one writer. Preserve terminal, signals and exit status. API mode starts a private ephemeral gateway per launch. |
| `hc-proxy hook codex` | Consume official hook JSON and emit either its neutral event response or a validated replacement. |
| `hc-proxy compact --format FORMAT` | Select a safe view from stdin and supply a recovery ID. |
| `hc-proxy show ID [--lines FIRST:LAST]` | Recover an original from the authorized session and workspace. |
| `hc-proxy report SESSION [--json]` | Report coverage, usage, cache, latency, outcomes and unavailable fields. |

## Transport

Start with a Go HTTP/SSE relay and an explicitly configured Responses provider. Keep observed HTTP bodies and SSE events intact. Preserve status, error body, order, pings, backpressure and cancellation. Strip hop-by-hop headers and replace the randomly generated local bearer credential with the user’s dedicated upstream credential. Bind to loopback on an ephemeral port, validate Host and route, use TLS to the fixed official destination, and reject redirects and ambient proxies. One incoming inference receives at most one upstream attempt. Only introduce WebSocket support after testing its protocol separately. [Codex configuration](https://learn.chatgpt.com/docs/config-file/config-reference) · [Responses](https://developers.openai.com/api/reference/resources/responses/methods/create)

Start with `POST /v1/responses`. Test each allowed auxiliary route and any native compaction calls before enabling transformations. A proposed first budget is 4 MiB for JSON inspection, 1 MiB per eligible output and eight concurrent requests. A session holding no projections can transparently stream an oversized body. For a transformed session, stop locally if inspection limits prevent safe replay. Require strict JSON and delimit fields before patching. [Codex field policy](codex-compaction.md#request-policy)

Keep Codex subscription authentication with the official client. Evaluate documented hooks, including model observation events and eligible `PostToolUse` output replacement, as their own integration. Validate precedence, nested calls, exit status and the active sandbox. [Codex hooks](https://learn.chatgpt.com/docs/hooks)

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
