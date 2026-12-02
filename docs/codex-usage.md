# Use Hypercompact with Codex

Hypercompact provides an opt-in local Responses API relay (`hc-proxy`) for Codex CLI. Native Codex subscription sessions keep their official connection, authentication, and binary execution unchanged.

## Install and launch

Install [Go 1.24 or later](https://go.dev/dl/) and Codex CLI (`codex`). From the repository root:

```sh
./install.sh
hypercomp codex -- --version
```

`./install.sh` installs `hypercomp`, `hc-hooks`, and `hc-proxy` into `~/.local/bin` (or a custom directory passed as `./install.sh /path/to/bin`).

| Command | Behavior |
| --- | --- |
| `hypercomp codex [args]` | Launches native `codex` with its official connection and ChatGPT/API authentication. |
| `hypercomp codex --profile api --mode observe -- exec "Run cargo test"` | Routes API-key traffic through `hc-proxy` in observation mode without modifying requests or SSE streams. Requires `OPENAI_API_KEY` (or `--api-key-env VAR`). |
| `hypercomp codex --profile api --mode compact -- exec "Run cargo test"` | Enables reversible compaction for attributed `cargo build`, `cargo check`, and `cargo test` outputs with exit code `0`. |
| `hypercomp codex show ID [--lines FIRST:LAST] [--session SESSION_ID]` | Recovers the exact original output (or 1-based inclusive line range) from local session state. |
| `hypercomp codex stats [--session SESSION_ID]` | Prints local counters: attempts, failures, eligible/projected outputs, byte counts, and provider token counters. |
| `hypercomp codex report [--session SESSION_ID]` | Prints a session report, or normalizes a Responses JSON/SSE payload read from stdin. |
| `hypercomp codex doctor` | Checks `codex` availability, `OPENAI_API_KEY` presence, state directory, and hook capabilities. |

## Protocol, hooks, and safety boundaries

- **Native vs. API-key profile**: `--mode observe` and `--mode compact` require `--profile api` and an explicit API key. Native subscription sessions stay on the official Codex transport.
- **Codex CLI hooks**: Hypercompact registers official lifecycle hooks with `hypercomp hooks install codex`. The `PreToolUse` hook wraps eligible shell commands through `hc-hooks exec` using `updatedInput.command`; the wrapper captures output, compacts only eligible successful results, and otherwise prints the original output. Hook mode is separate from the Responses API relay.
- **Deterministic attribution and replay**: Only new trailing `function_call_output` items attributed by `call_id` to a matching `exec_command` or `shell_command` invocation of `cargo build|check|test` with `Process exited with code 0` (and no client truncation markers, `tty: true`, or escalated permissions) are compacted. Originals and views are committed atomically to private `0700`/`0600` state (`$HC_CODEX_STATE_DIR` or `~/.local/state/hypercompact/codex`) before forwarding, reused identically on retries and `/v1/responses/compact`, and checked on disk before every subsequent turn. If persisted state for a transformed session is missing or altered, `hc-proxy` fails locally with HTTP 409 before sending anything upstream.

## Reproduce tests

Run unit tests, vet, and binary builds:

```sh
go test -race -v ./...
go vet ./...
go build -o bin/hc-proxy ./cmd/hc-proxy
```

Run the original Codex transport smoke test and the full `hc-proxy` + `hypercomp codex` integration suite (real `codex` CLI against a local loopback Responses server, zero external calls):

```sh
python3 tests/codex_transport_smoke.py
python3 tests/codex_proxy_smoke.py ./bin/hc-proxy
./install.sh /tmp/hc-install-test
python3 tests/codex_proxy_smoke.py /tmp/hc-install-test/hypercomp
```

`tests/codex_proxy_smoke.py` verifies native passthrough, observation mode without secret leakage, compaction with two tool round-trips, byte-for-byte and `--lines` recovery, replay stability, HTTP 429 propagation, `SIGINT` cancellation, and local fail-closed behavior on state loss. For hook setup and its smoke test, see the [hooks CLI guide](hooks-cli.md).

## Benchmark comparison (Codex vs. Caveman Wrap)

`tests/codex_caveman_eval.py` compares `native`, `hypercompact-observe`, `hypercompact`, and `wrap` (`caveman wrap codex`) under fixed `--model`, `--effort`, and `--sandbox` across eligible cases (`cargo-progress`, `cargo-tests`) and non-eligible controls (`literal-control`, `structured-json`).

Run the free simulated comparison (real `codex` CLI + loopback Responses server):

```sh
python3 tests/codex_caveman_eval.py --simulated --repetitions 1 > /tmp/codex-sim.jsonl
python3 tests/codex_caveman_eval.py --summarize /tmp/codex-sim.jsonl
```

Run a billed live comparison (only with valid `OPENAI_API_KEY` and explicit `--allow-billed`):

```sh
python3 tests/codex_caveman_eval.py --run-live --allow-billed --model gpt-5.4 --effort low --repetitions 2 > /tmp/codex-live.jsonl
python3 tests/codex_caveman_eval.py --summarize /tmp/codex-live.jsonl --input-price 2.50 --cached-input-price 0.25 --output-price 10.00
```
