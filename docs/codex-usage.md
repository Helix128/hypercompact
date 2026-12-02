# Codex CLI

Install Hypercompact's Codex hooks once, then run `codex` as usual. Codex keeps its configured authentication and provider connection.

```sh
hypercomp hooks install codex
hypercomp hooks status
codex
```

Run [the installer](../README.md#install-and-launch) first if `hypercomp` is missing. Use `--scope project` to write to the current checkout's `.codex/hooks.json`. The default is user scope and compact mode. [Hook setup and commands](hooks-cli.md)

## How the hook works

The `PreToolUse` hook rewrites the command input for eligible shell calls so that `hc-hooks exec` can capture their output. The wrapper runs the command and returns a shorter view when the command succeeds and the view meets the savings threshold. When the Codex sandbox prevents the wrapper from saving the original, the wrapper prints the literal output.

Compacted results contain an `hc-hooks show` command. Run it from the same workspace. Use `hypercomp hooks stats --agent codex` for hook counters. [Recovery and local state](hooks-cli.md#local-state--verification)

## Optional API relay

Use the relay when you want provider usage counters or want to test compaction in the Responses API request. The launcher starts `hc-proxy` on loopback and configures Codex to use it for that session. Set `OPENAI_API_KEY` in your environment, or pass `--api-key-env VAR` to select another variable.

```sh
hypercomp codex --profile api --mode observe -- exec "Run cargo test"
hypercomp codex --profile api --mode compact -- exec "Run cargo test"
```

Observe mode records eligible output and provider usage without changing the request body. Compact mode can shorten attributed, successful `cargo build`, `cargo check`, or `cargo test` output. The relay persists originals before forwarding a compacted result and reuses the same bytes when Codex replays it. Plain `hypercomp codex` takes the native path and launches Codex as usual. [Relay commands, state, and replay rules](proxy.md)

| What you need | Hook sessions | API relay sessions |
| --- | --- | --- |
| Recover output | `hc-hooks show ID` | `hc-proxy show ID --session SESSION_ID` |
| Read counters | `hypercomp hooks stats --agent codex` | `hc-proxy stats --session SESSION_ID` |

Use the ID printed in the recovery marker. The relay prints its session ID to stderr at launch.

## Verify locally

The transport and proxy smoke tests run the real Codex CLI against loopback fixtures. The proxy test covers observe and compact modes, exact recovery, byte-identical replay, HTTP 429, cancellation, and the guard for missing transformed state. The hooks smoke test exercises command wrapping and the fallback to literal output under the read-only sandbox.

```sh
./install.sh /tmp/hypercompact-bin
python3 tests/codex_transport_smoke.py
python3 tests/codex_proxy_smoke.py /tmp/hypercompact-bin/hypercomp
python3 tests/hooks_smoke.py /tmp/hypercompact-bin/hypercomp
```

## Compare with Caveman Wrap

The comparison script runs native Codex, relay observe and compact modes, and Caveman Wrap under the same model, effort, and sandbox settings. It includes two Cargo workloads and two controls. Run the simulated comparison with a local Responses API fixture.

```sh
python3 tests/codex_caveman_eval.py --simulated --repetitions 1 > /tmp/codex-sim.jsonl
python3 tests/codex_caveman_eval.py --summarize /tmp/codex-sim.jsonl
```

The live comparison uses your API key and requires `--allow-billed`. The prices in this command are inputs for the estimate. Set them for the rates you want to evaluate.

```sh
python3 tests/codex_caveman_eval.py --run-live --allow-billed --model gpt-5.4 --effort low --repetitions 2 > /tmp/codex-live.jsonl
python3 tests/codex_caveman_eval.py --summarize /tmp/codex-live.jsonl --input-price 2.50 --cached-input-price 0.25 --output-price 10.00
```

The saved [hook benchmark](hooks-cli.md#benchmarks) is a separate comparison using Codex's hook integration.
