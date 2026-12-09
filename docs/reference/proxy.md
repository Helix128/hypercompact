# Codex Responses API relay

`hypercomp proxy` runs a loopback HTTP relay for Codex sessions that use an API key. Use the API profile when you want to measure provider token usage, or to shorten eligible Cargo output in a Responses API request. For everyday Codex sessions with installed hooks, start `codex` normally. See [Codex setup](../guides/codex.md).

> [!NOTE]
> The "Evaluation" and "Remaining verification" sections below are a plan. The release gates are proposed criteria, and no results have been measured against them.

## Commands

- `hypercomp proxy run codex --profile api [--mode observe|compact] [--model MODEL] [--session ID] [--upstream URL] [--api-key-env VAR] [--router] [--] [args...]` starts the relay and points Codex at it. The default API mode is `observe`; `--router` (or `HC_ROUTER=1`) opts into the cost-aware router.
- `hypercomp proxy run codex --profile native -- [args...]` starts Codex with its configured provider and authentication.
- `hypercomp codex show ID [--lines FIRST:LAST] [--session ID]` recovers the exact original or an inclusive line range.
- `hypercomp proxy facts <REF_ID>`, `hypercomp proxy search <REF_ID>`, and `hypercomp proxy around <REF_ID>` provide progressive recovery with the same session selection as `show` and the [shared evidence options](hooks-cli.md#commands).
- `hypercomp codex stats [--session ID]` prints request, output, byte, and provider token counters.
- `hypercomp codex report [--session ID]` reports a stored session or reads Responses JSON or SSE from stdin.
- `hypercomp codex doctor [codex]` inspects CLI availability, API key presence, and local state settings.

`hypercomp codex --profile api` invokes the same launcher. The `show`, `search`, `around`, `facts`, `stats`, `report`, and `doctor` subcommands are also available under `hypercomp codex`.

## Transport

The relay binds to `127.0.0.1` on an ephemeral port. Codex authenticates to it with a random local bearer token, and the relay uses the upstream API key and strips hop-by-hop headers. It defaults to `https://api.openai.com/v1`, allows plain HTTP for loopback fixtures, and accepts HTTP and SSE on `POST /v1/responses` and `POST /v1/responses/compact`. See [boundary and state protections](../../SECURITY.md) and the [transport smoke test](../architecture/codex-transport.md#transport-smoke-test).

## Compaction and recovery

Observe mode forwards the request body unchanged and records available usage. Compact mode looks for successful `cargo build`, `cargo check` and `cargo test` results whose call IDs match shell calls seen in an earlier response. Results with truncation markers, TTY mode or escalated permissions stay literal. The relay patches the selected output strings and leaves the surrounding request bytes alone. See [request policy](../architecture/codex-transport.md#request-policy).

The relay saves each decision and any changed original before forwarding. Retries reuse the saved views, including when Codex sends `/v1/responses/compact`. A model mismatch, a divergent transformed history or the loss of required state returns HTTP 409 locally. The session holds up to 64 MiB and closed sessions expire after 24 hours. See [storage and credential handling](../../SECURITY.md).

When `--router` (or `HC_ROUTER=1`) is enabled in compact mode, the coordinator uses `NewWithRouter` to evaluate versioned `codec/v1/*` candidates with `CostPolicy` and `VerifyProtectedInvariants` (default OFF; the legacy projections remain the default). `PressureTelemetry()` separates `ProviderPrefixMetrics` (prefix stability, cache writes, bust events) from `LocalStoreMetrics` (`LocalStoreReads`, `LocalStoreHits`, `LocalStoreBytesScanned`). See [context router status](../architecture/context-router.md).

Recover a result from the same workspace using the output ID from the marker and the session ID printed when the relay starts:

```sh
hypercomp codex show ID --session SESSION_ID
```

Or use progressive recovery with `facts`, `search`, and `around`:

```sh
hypercomp proxy around REF_ID QUERY --context 2
```

## Evaluation

The plan starts with 24 reproducible tasks in six groups: logs, structured data, code search, tools and skills, long sessions, and controls with no eligible content. At least one task per group is held out, each pair runs three times, cold and warm caches are kept separate, and the model, effort, permissions and budget are fixed. See [benchmark protocol](../benchmarks/evaluation.md).

| Gate | Proposed release criterion |
| --- | --- |
| Protocol | All fixtures pass. Exercise live tools, interruption and supported resumption. |
| Evidence | Every transformed original is recoverable and exact. Preserve all critical diagnostics. |
| Quality | Zero critical regressions and zero confirmed new holdout failures. Publish paired task success and uncertainty. |
| Savings | Target at least 10% median total-token reduction in eligible tasks and at most 2% median regression in controls. Report actual usage, cache and cost per solved task. |
| Latency | Plan for replay overhead at p95 of at most 25 ms for gateway and 75 ms for hook. Target at most 5% median slowdown on eligible live tasks. |
| Isolation | Verify protection against cross-session access, untrusted requests, repeated upstream attempts, exposed keys and sandbox changes. |
| Caveman | Claim improvement only in a matched client, version, mode and corpus. Report any incremental effect of combining them. |

<details>
<summary>Remaining verification checklist</summary>

1. Reproduce the existing transport smoke test. Add observed gateway mode with errors, streaming, cancellation and live first-party API verification.
2. Integrate projection, retention, strict parser, atomic storage and recovery. Exercise bytes, encoding, boundaries, concurrent calls and malformed content.
3. Verify real CLI behavior for error statuses, reconnects, native compact, permissions and rollback. Test local HTTP for redirects, limits, ping intervals, truncated streams and upstream cancellation.
4. Complete the benchmark and publish per-client coverage. Release tested hooks and supported platforms after verification (Linux x86-64 and WSL2 are the initial targets).

</details>
