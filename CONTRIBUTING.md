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

For local hook measurements, run `python3 tests/hooks_bench.py /tmp/hypercompact-bin/hypercomp`. It feeds synthetic hook events, and both the benchmark and the hook smoke test exercise the Antigravity adapter through local fixtures.

---

## Adding a compactor

Every compactor must keep the original output recoverable. Recovery recomputes the saved decision to verify it, so transformations have to be deterministic.

- Add or update focused tests in the package that owns the logic, including unchanged and ineligible inputs.
- Keep the existing eligibility gates.
- Keep the fail-open behavior of `hypercomp exec`.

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
