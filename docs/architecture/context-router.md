# Context Router Adoption Decision Matrix

This document publishes the explicit adoption status, validity scope, invariant requirements, and complexity justification for each representation and router component in Hypercompact, grounded in the local fixture harness (`/tmp/hc-router-baseline/final-router-eval.json`, `/tmp/hc-router-baseline/final-matrix-eval.json`) and local Qwen3.5-0.8B / Qwen3.5-2B runs (with Qwen2.5-0.5B/1.5B retained as historical baseline).

> [!IMPORTANT]
> **Paid live-provider benchmark gate:** Zero paid API calls were executed in this evaluation. Live first-party provider benchmarks (Claude Code / Codex API with real cache reads/writes, latency, and task-success rates) remain gated behind **separate explicit user authorization** before any `EXPERIMENTAL` or `OPT_IN_READY` codec/router mode can be promoted to `ADOPTED_DEFAULT`.

---

## 1. Adoption Decision Matrix

| Representation / Mode | Status | Validity Scope | Invariants & Verification | Complexity Justification & Evidence |
| --- | --- | --- | --- | --- |
| `literal` (passthrough) | `ADOPTED_DEFAULT` | Always-available fallback and baseline when compaction is ineligible, unverified, or fails minimum token savings. | Exact original bytes; 100% protected invariant preservation. | Zero transformation overhead; serves as mandatory competition baseline (`native` 1.0000 success in 9-arm matrix). |
| Legacy structural folds (`cargo`, `go`, `pytest`, `git`, `json`, `build-progress`, `install-log`, `web-nav`) | `ADOPTED_DEFAULT` | Default `hc-hooks` / `hc-proxy` `--mode compact` without `--router`. | Exact original stored in workspace-scoped session store; 27/27 exact recovery + 4/4 literal controls in `hooks_bench.py`. | Low-complexity deterministic folds with backward-compatible legacy store keys; default path requires no router opt-in. |
| Evidence index + progressive recovery (`L0`–`L4`: `facts`, `search`, `around`, `show`, MCP `artifact_evidence`) | `ADOPTED_DEFAULT` | All compacted artifacts in `hc-hooks`, `hc-proxy`, and read-only MCP (`--evidence-workspace`). | Exact byte-offset ranges, RE2/literal search, bounded 8 KiB pages, 1-based line numbers. | Avoids re-reading full artifacts (`index` $0.00614450 vs `hc-current` $0.01851875 in 9-arm matrix; 10k-line needle recovered in 33–56 tokens vs 7,509–100,023). |
| Opt-in cost-aware router (`--router` / `HC_ROUTER=1`) + `CostPolicy` + `VerifyProtectedInvariants` | `OPT_IN_READY` | Experimental opt-in in `hc-hooks` (`handle`, `exec`) and `hc-proxy` (`run`). Default remains OFF. | `VerifyProtectedInvariants` checks exit status, errors, warnings, paths, lines, symbols, IDs, versions, numbers/units, negations, constraints, assertions, frames, edit anchors, contracts; unverified candidates are rejected. | `token-router` achieved 0.8333 success at $0.00516825 (2,988 input tok) and `full-router` 0.8333 at $0.00599375 (3,833 input tok) vs `native` $0.15551425 (112,576 input tok) in 9-arm local matrix. Needs live-provider validation before default activation. |
| `codec/v1/table-schema`, `codec/v1/search-grouped`, `codec/v1/mixed-tests`, `codec/v1/path-prefix`, `codec/v1/diagnostics-columnar` | `OPT_IN_READY` | Versioned `codec/v1/*` candidates emitted only when `--router` / `HC_ROUTER=1` is enabled; unknown future versions (`codec/v99/*`) fail closed on replay. | `AllCodecKindsV1()`, `SelectReplayWithApproved`, and `VerifyProtectedInvariants` enforce exact invariant checks and deterministic replay. | `codec/v1/search-grouped` verified `true` on `path_prefix` (391 vs 450 literal tok) and `search_grouped` (144 vs 240 literal tok), whereas `existing-fold` failed invariant verification (`false`). |
| Pressure & anchored checkpoint coordinator (`PlanPressureAndCheckpoint`, `ProviderPrefixMetrics` vs `LocalStoreMetrics`) | `OPT_IN_READY` | Opt-in `--router` `PreCompact` / `PostCompact` hook manifest emission and `hc-proxy` `PressureTelemetry()`. | Preserves recent turns, emits anchored `Checkpoint` manifest, separates provider prefix cache metrics from local store reads/hits. | Verified in `pressure_test.go` and `checkpoint_pressure_trials` (`mask` at reserve 300 with `unchanged_prefix_tokens: 1223`; `native_compact` at reserves 80 and 3,500). |

---

## 2. Summary of Gates

- **Passed locally:**
  - Zero external Go runtime dependencies (enforced by `TestNoExternalDependencies` in `internal/arch_test.go`; repository licensed under [GPL-3.0](../../LICENSE)).
  - Forward/backward store compatibility, unknown codec fail-closed (`codec/v99/future`), workspace quotas, and multi-client isolation (`internal/adapters/storage/fs/compat_test.go`).
  - Protected invariant enforcement (`VerifyProtectedInvariants`) and fallback token estimator calibration (`EstimateTokens`).
  - 9-arm local matrix comparison (`final-matrix-eval.json`) and local Qwen3.5-0.8B / Qwen3.5-2B evaluations (`llama-server`, thinking disabled).
- **Awaiting separate user authorization:**
  - Paid live-provider benchmarks (`--allow-paid` remains `False` by default in `tests/router_matrix_eval.py`) to measure real provider prompt-cache hit/write rates, end-to-end latency, and task success on production workloads before changing any `OPT_IN_READY` item to `ADOPTED_DEFAULT`.
- **Removed from `main`:**
  - **Moved to exclusive local branches:** `exp/stack-codecs` (`codec/v1/stack-frame-ranges`, `codec/v1/stack-offset-exceptions`), `exp/terse-micro` (`terse`, `micro-v1`), and `exp/unpinned-codecs` (`dependency-version-runs`, `repeat-ranges`, `json-minified`).
  - **Deleted (100% rejected):** `codec/v1/diagnostics-delta` / `compiler-delta` and bare pointer-only `short_l0` without facts/search hints.
