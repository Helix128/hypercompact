# Codex CLI

Install the hooks once, then run `codex` as usual. Codex keeps its own authentication and provider connection.

```sh
hypercomp hooks install codex
hypercomp hooks status
codex
```

If `hypercomp` is missing, run [the installer](../../README.md#install-and-launch) first. The default is user scope and compact mode. Use `--scope project` to write to the current checkout's `.codex/hooks.json`. [Hook setup and commands](../reference/hooks-cli.md)

---

## How the hook works

The `PreToolUse` hook rewrites the command input of eligible shell calls so that `hc-hooks exec` can capture their output. The wrapper runs the command and returns a shorter view when the command succeeds and the view clears the savings threshold. If the Codex sandbox stops the wrapper from saving the original, it prints the literal output instead.

Compacted results include an `hc-hooks show` command. Run it from the same workspace. For hook counters, use `hypercomp hooks stats --agent codex`. [Recovery and local state](../reference/hooks-cli.md#local-state-and-verification)

---

## Optional API relay

Use the relay when you want provider usage counters, or want to test compaction inside the Responses API request. The launcher starts `hc-proxy` on loopback and points Codex at it for that session. Set `OPENAI_API_KEY`, or pass `--api-key-env VAR` to use another variable.

```sh
hypercomp codex --profile api --mode observe -- exec "Run cargo test"
hypercomp codex --profile api --mode compact -- exec "Run cargo test"
```

| Mode | What it does |
| --- | --- |
| `observe` | Records eligible output and provider usage without changing the request body |
| `compact` | Shortens attributed, successful `cargo build`, `cargo check` or `cargo test` output |

In compact mode the relay saves the originals before forwarding a compacted result, and reuses the same bytes when Codex replays it. Plain `hypercomp codex` takes the native path and launches Codex as usual. [Relay commands, state and replay rules](../reference/proxy.md)

Hooks and the relay use different recovery commands:

| What you need | Hook sessions | API relay sessions |
| --- | --- | --- |
| Recover output | `hc-hooks show ID` | `hc-proxy show ID --session SESSION_ID` |
| Read counters | `hypercomp hooks stats --agent codex` | `hc-proxy stats --session SESSION_ID` |

Use the ID from the recovery marker. The relay prints its session ID to stderr at launch.

---

## Verify locally

The transport and proxy smoke tests run the real Codex CLI against loopback fixtures. The proxy test covers observe and compact modes, exact recovery, byte-identical replay, HTTP 429, cancellation and the guard for missing transformed state. The hooks smoke test covers command wrapping and the fallback to literal output under the read-only sandbox.

```sh
./install.sh /tmp/hypercompact-bin
python3 tests/codex_transport_smoke.py
python3 tests/codex_proxy_smoke.py /tmp/hypercompact-bin/hypercomp
python3 tests/hooks_smoke.py /tmp/hypercompact-bin/hypercomp
```

---

## Benchmarks

See the [benchmark results](../benchmarks/results.md) for the Codex comparison, examples and estimated costs.
