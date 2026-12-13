# Context Router Adoption Status

The matrix covers default and experimental representations. It cites the local native hook comparison, router fixtures and local Qwen evaluations. [Native hook comparison](../benchmarks/results.md#local-native-hook-comparison)

No paid API calls were run for these results. Live provider benchmarks, which measure real cache reads and writes, latency and task success on Claude Code or Codex API, need explicit user authorization. Until they run, no `OPT_IN_READY` component moves to `ADOPTED_DEFAULT`.

## Adoption decision matrix

| Representation / Mode | Status | Validity Scope | Invariants & Verification | Complexity Justification & Evidence |
| --- | --- | --- | --- | --- |
| `literal` (passthrough) | `ADOPTED_DEFAULT` | Always-available fallback and baseline when compaction is ineligible, unverified, or fails minimum token savings. | Exact original bytes; 100% protected invariant preservation. | Zero transformation overhead; serves as mandatory competition baseline (`native` 1.0000 success in local matrix). |
| Legacy structural folds (`cargo`, `go`, `pytest`, `git`, `json`, `build-progress`, `install-log`, `web-nav`) | `ADOPTED_DEFAULT` | Default `hypercomp` / `hypercomp proxy` `--mode compact` without `--router`. | Exact original stored in workspace-scoped session store; 27/27 exact recovery + 4/4 literal controls in `hooks_bench.py`. | Simple folds with backward-compatible legacy store keys; default path requires no router opt-in. |
| Passing groups, JSON columns and passing-suite repeats | `ADOPTED_DEFAULT` | Fresh eligible results in native Claude and Codex compact mode. | Pinned views, exact recovery and stable replay. Repeats require verified, byte-identical earlier evidence in the same session and a favorable cache and recovery estimate. | The local hook benchmark recovered all 27 transformed fixtures and left all four controls untouched. |
| Evidence index + progressive recovery (`L0`–`L4`: `facts`, `search`, `around`, `show`, MCP `artifact_evidence`) | `ADOPTED_DEFAULT` | All compacted artifacts in `hypercomp`, `hypercomp proxy`, and read-only MCP (`--evidence-workspace`). | Exact byte-offset ranges, RE2/literal search, bounded 8 KiB pages, 1-based line numbers. | Avoids re-reading full artifacts (`index` $0.00614450 vs `hc-current` $0.01851875 in local matrix; 10k-line needle recovered in 33–56 tokens vs 7,509–100,023). |
| Opt-in cost-aware router (`--router` / `HC_ROUTER=1`) + `CostPolicy` + `VerifyProtectedInvariants` | `OPT_IN_READY` | Opt-in in `hypercomp` (`handle`, `exec`) and `hypercomp proxy` (`run`). Default remains OFF. | `VerifyProtectedInvariants` checks exit status, errors, warnings, paths, lines, symbols, IDs, versions, numbers/units, negations, constraints, assertions, frames, edit anchors, contracts; unverified candidates are rejected. | `token-router` achieved 0.8333 success at $0.00516825 (2,988 input tok) and `full-router` 0.8333 at $0.00599375 (3,833 input tok) vs `native` $0.15551425 (112,576 input tok) in local matrix. Needs live-provider validation before default activation. |
| `codec/v1/table-schema`, `codec/v1/search-grouped`, `codec/v1/mixed-tests`, `codec/v1/path-prefix`, `codec/v1/diagnostics-columnar` | `OPT_IN_READY` | Versioned `codec/v1/*` candidates emitted only when `--router` / `HC_ROUTER=1` is enabled; unknown future versions (`codec/v99/*`) fail closed on replay. | `AllCodecKindsV1()`, `SelectReplayWithApproved`, and `VerifyProtectedInvariants` enforce exact invariant checks and byte-exact replay. | `codec/v1/search-grouped` verified `true` on `path_prefix` (391 vs 450 literal tok) and `search_grouped` (144 vs 240 literal tok), whereas `existing-fold` failed invariant verification (`false`). |
| Pressure & anchored checkpoint coordinator (`PlanPressureAndCheckpoint`, `ProviderPrefixMetrics` vs `LocalStoreMetrics`) | `OPT_IN_READY` | Pressure trials and `hypercomp proxy` telemetry. | Preserves recent turns, renders anchored checkpoints and separates provider prefix cache metrics from local store reads and hits. | Verified in `pressure_test.go` and `checkpoint_pressure_trials` (`mask` at reserve 300 with `unchanged_prefix_tokens: 1223`; `native_compact` at reserves 80 and 3,500). |

## Gates and branch separation

Local verification covers these checks, and all passed:

- Go dependencies are restricted to [`golang.org/x/sys/windows`](https://pkg.go.dev/golang.org/x/sys/windows) for Windows system APIs (`TestExternalDependencies` in `internal/arch_test.go`; the repository is licensed under [GPL-3.0](../../LICENSE));
- store upgrade and downgrade safety (`codec/v99/future` fails closed, workspace quotas, multi-client isolation in `internal/adapters/storage/fs/compat_test.go`);
- protected invariant checks;
- calibration of the fallback token estimator (`EstimateTokens`);
- local Qwen3.5-0.8B and Qwen3.5-2B runs.

Paid live-provider benchmarks (`--allow-paid` defaults to `False` in `tests/router_matrix_eval.py`) have not been run and need separate authorization.

Experimental codecs were moved out of `main` into local branches (`exp/stack-codecs`, `exp/terse-micro`, `exp/unpinned-codecs`). Rejected variants were deleted: `codec/v1/diagnostics-delta` and `compiler-delta`, and the bare pointer-only `short_l0` without facts/search hints.

## Existing-fold fallback and cache-aware pricing

`existing-fold` (the legacy structural fold for the caller's kind) is now a router fallback candidate. It is considered only when no verified, approved `codec/v1/*` candidate exists, and never competes with one. `Candidates` marks it `Verified` only when `VerifyProtectedInvariants` passes for that specific output, and `AllCodecKindsV1()` includes it so `SelectReplay*` can choose it.

Before this change it was never marked verified, so outputs with no matching `codec/v1/*` shape fell back to literal. For example, a `cargo-progress` output of 6,589 bytes stayed literal although its fold was 318 bytes and passed the invariants. On the same input the router now selects `existing-fold`, and the `literal-control` output still stays literal.

Replay is byte-exact for this kind: the selected view is accepted only if `Replay(kind, ...)` reproduces it byte for byte, otherwise the router returns the original. Unknown `codec/vN/*` versions are still unsupported by `Replay` and fail closed to literal. An `existing-fold` view that fails the invariants is never selected.

`CostPolicy.Evaluate` now uses the pricing profile's cache rates. With `ExpectedRemainingTurns` (K, default 4; 0 disables cache pricing) the admitted token price is one cache write plus K cached reads, `(CacheWritePer1M + K * CachedReadPer1M) / UncachedInputPer1M`, in units of one uncached presentation. The difference from 1 is reported as `CacheWritePremium` (when above 1) or `CacheReadSavings` (when below 1). Because recovery and risk penalties are not scaled, a larger factor makes token savings count for more against them. `NamedPricingProfile` provides rates copied from `tests/benchmark_costs.py` (checked 2026-12-02): `claude-sonnet-5-5-{5m,1h}`, `claude-opus-5-5-{5m,1h}`, and `gpt-6.2-sol-{30m,12h}`.
