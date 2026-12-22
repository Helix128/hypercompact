# Contributing

Hypercompact has two main paths: the installed hooks and the optional Codex API relay. Run the tests for the path you changed, and describe the user-visible behavior in your pull request. [Architecture](ARCHITECTURE.md)

If you work with a coding agent, see the repository instructions in [AGENTS.md](AGENTS.md).

---

## Build and verify

From the repository root, with Go 1.24 or later:

```sh
go build ./...
go test -race ./...
go vet ./...
./install.sh /tmp/hypercompact-bin
```

The installer puts the single `hypercomp` binary in the directory you choose. The smoke tests run against loopback fixtures. Run `python3 tests/codex_transport_smoke.py` before changing proxy transport. That test needs the Codex CLI on `PATH`. The other smoke tests below take the matching binary as an argument.

```sh
python3 tests/claude_code_smoke.py /tmp/hypercompact-bin/hypercomp
python3 tests/codex_proxy_smoke.py /tmp/hypercompact-bin/hypercomp
python3 tests/hooks_smoke.py /tmp/hypercompact-bin/hypercomp
python3 tests/codex_transport_smoke.py
```

The Claude Code smoke test uses a local Messages API fixture with temporary configuration and credentials, and compares native, observe and compact output. The Codex proxy smoke test also covers replay, HTTP 429, cancellation and state guards. The hook smoke test covers command wrapping and the read-only sandbox fallback.

For local hook measurements, run `python3 tests/hooks_bench.py /tmp/hypercompact-bin/hypercomp`. It feeds synthetic hook events, and both the benchmark and the hook smoke test exercise the Antigravity adapter through local fixtures.

---

## Adding a compactor

Every compactor must keep the original output recoverable. Recovery recomputes the saved decision to verify it, so transformations have to be deterministic.

- Add or update focused tests in the package that owns the logic, including unchanged and ineligible inputs.
- Keep the existing eligibility gates.
- Keep the fail-open behavior of `hypercomp exec`.

---

## Proposed relay release gates

These are proposed criteria. No results have been measured against them. The [evaluation protocol](docs/benchmarks/evaluation.md) covers how to run comparisons.

The plan starts with 24 reproducible tasks in six groups (logs, structured data, code search, tools and skills, long sessions, controls with no eligible content), with at least one held-out task per group, three runs per pair, separate cold and warm caches, and fixed model, effort, permissions and budget.

| Gate | Proposed criterion |
| --- | --- |
| Protocol | All fixtures pass, including live tools, interruption and supported resumption. |
| Evidence | Every transformed original is recoverable and exact, and critical diagnostics are preserved. |
| Quality | No critical regressions or confirmed new holdout failures; publish paired task success and uncertainty. |
| Savings | At least 10% median total-token reduction in eligible tasks and at most 2% median regression in controls. |
| Latency | p95 replay overhead at most 25 ms for the gateway and 75 ms for hooks; at most 5% median slowdown on live tasks. |
| Isolation | No cross-session access, untrusted requests, repeated upstream attempts, exposed keys or sandbox changes. |
| Caveman | Claim improvement only in a matched client, version, mode and corpus, and report the effect of combining them. |

Still to verify before release: error, streaming and cancellation paths with a live first-party API; boundaries, encoding, concurrent calls and malformed content; and real CLI behavior on errors, reconnects, native compaction, permissions and rollback. Linux x86-64 and WSL2 are the initial targets.

---

## Releases

The "CI and releases" workflow runs on pull requests and pushes to `main`. It runs Go tests with the race detector, Python unit tests, and a smoke test of the packaged Linux binaries on amd64 and arm64. CI signs `checksums.txt` with the `HYPERCOMPACT_SIGNING_SEED` Actions secret and publishes both archives with the checksum file and its signature.

- Stable publishes from a pushed `vX.Y.Z` tag and marks the release as Latest. Tag the tested commit on `main` when publishing a new stable version.
- Nightly checks the default branch daily at 06:23 UTC and can be triggered manually from the Actions tab. It skips commits already published as a nightly or as the latest stable. Each remaining tested commit gets its own `nightly-<commit-sha>` prerelease. The stable installer continues to follow Latest.

---

## Pull request checklist

- [ ] Explain the problem and the smallest behavior change that solves it.
- [ ] Add tests for new non-trivial behavior and update the affected documentation.
- [ ] Run the relevant Go checks and the smoke tests available in your environment.
- [ ] Leave out secrets, session state and generated benchmark output, unless the change needs them.
- [ ] Confirm any new third-party dependency or bundled asset is compatible with GPL-3.0.

---

See [Architecture](ARCHITECTURE.md) for package boundaries and [GPL 3.0](LICENSE) for the license.
