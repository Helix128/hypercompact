# Contributing

Hypercompact's two main paths are installed hooks and the optional Codex API relay. Use the tests for the path you changed, and include the user-visible behavior in your pull request. [Architecture](ARCHITECTURE.md)

## Build and verify

Run the following from the repository root with Go 1.24 or later.

```sh
go build ./...
go test -race ./...
go vet ./...
./install.sh /tmp/hypercompact-bin
```

The installer puts all three commands in the selected directory. The Codex and Claude smoke tests need the respective CLI on `PATH`. They use loopback fixtures.

```sh
python3 tests/claude_code_smoke.py /tmp/hypercompact-bin/hypercomp
python3 tests/codex_proxy_smoke.py /tmp/hypercompact-bin/hypercomp
python3 tests/hooks_smoke.py /tmp/hypercompact-bin/hypercomp
python3 tests/codex_transport_smoke.py
```

For local hook measurements, run `python3 tests/hooks_bench.py /tmp/hypercompact-bin/hc-hooks`. This benchmark uses synthetic hook events. Both the benchmark and the hook smoke test exercise the Antigravity adapter using local fixtures.

## Adding a compactor

Compaction must preserve the original output for recovery. Keep transformations deterministic: recovery verifies the saved decision by recomputing its view. Add or update focused tests in the package that owns the compaction logic, including unchanged or ineligible input cases. Preserve the existing eligibility gates and fail-open behavior of `hc-hooks exec`.

## Pull request checklist

- Explain the problem and the smallest behavior change that solves it.
- Add tests for new non-trivial behavior and update affected documentation.
- Run the relevant Go checks and smoke tests available in your environment.
- Do not include secrets, session state, or generated benchmark output unless the change specifically requires it.

## Repository instructions

Read [AGENTS.md](AGENTS.md) before working. Never use or invoke Antigravity from Codex or Claude, including through a shell, tool, intermediary, or its credentials. The first `hc-proxy` phase covers Codex CLI and the Responses API. Run `python3 tests/codex_transport_smoke.py` before changing proxy transport.

See [Architecture](ARCHITECTURE.md) for the package boundaries and [GPL 3.0](LICENSE) for the project license.
