# Codex CLI

Install the hooks once, then run `codex` as usual. Codex keeps its own authentication and provider connection.

Register the Codex hooks for your user account:

```sh
hypercomp hooks install codex
```

Check that the hooks are active:

```sh
hypercomp hooks status
```

Launch Codex normally:

```sh
codex
```

If `hypercomp` is missing, run [the installer](../../README.md#install-and-launch) first. The default is user scope and compact mode. Use `--scope project` to write to the current checkout's `.codex/hooks.json`. See [hook setup and commands](../reference/hooks-cli.md).

## How the hook works

Because Codex CLI hooks cannot directly rewrite a shell tool's output after it runs, Hypercompact's `PreToolUse` hook wraps eligible shell commands with `hypercomp exec`. The wrapper runs the command, saves the original output to disk, and returns a shorter view when the command succeeds and clears the savings threshold. If Codex's read-only sandbox blocks the wrapper from saving the original, it falls back open and prints the literal output instead.

Compacted results include an `hypercomp show` command. Run it from the same workspace:

```sh
hypercomp show 0123456789abcdef0123456789abcdef
```

To see hook counters for Codex:

```sh
hypercomp hooks stats --agent codex
```

See [recovery and local state](../reference/hooks-cli.md#local-state-and-verification) for state paths and permissions.

## Optional API relay

Use the relay when you want provider token usage counters, or want to test compaction inside the Responses API request itself. The launcher starts `hypercomp proxy` on loopback and points Codex at it for that session. Set `OPENAI_API_KEY`, or pass `--api-key-env VAR` to use another variable.

Run in `observe` mode to record eligible output and provider usage without changing the request body:

```sh
hypercomp codex --profile api --mode observe -- exec "Run cargo test"
```

Run in `compact` mode to shorten attributed, successful `cargo build`, `cargo check`, or `cargo test` output (and save originals before forwarding so Codex replays stay byte-identical):

```sh
hypercomp codex --profile api --mode compact -- exec "Run cargo test"
```

Plain `hypercomp codex` takes the native path and launches Codex as usual. See [relay commands, state and replay rules](../reference/proxy.md).

> [!NOTE]
> Hooks and the API relay keep separate artifact stores. For relay sessions, use the `SESSION_ID` printed to stderr when the relay starts.

Recover an artifact from an API relay session:

```sh
hypercomp codex show ID --session SESSION_ID
```

Read counters for an API relay session:

```sh
hypercomp codex stats --session SESSION_ID
```

## Verify locally

The transport and proxy smoke tests run the real Codex CLI against loopback fixtures. First build the binaries into a temporary folder:

```sh
./install.sh /tmp/hypercompact-bin
```

Run the transport smoke test:

```sh
python3 tests/codex_transport_smoke.py
```

Run the proxy smoke test (observe, compact, recovery, replay, HTTP 429, cancellation, and state guards):

```sh
python3 tests/codex_proxy_smoke.py /tmp/hypercompact-bin/hypercomp
```

Run the hooks smoke test (command wrapping and read-only sandbox fallback):

```sh
python3 tests/hooks_smoke.py /tmp/hypercompact-bin/hypercomp
```

## Benchmarks

See [benchmark results](../benchmarks/results.md) for the Codex comparison, examples, and estimated costs.
