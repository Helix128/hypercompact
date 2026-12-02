# Use Hypercompact with Claude

Install Hypercompact from the [quickstart](../README.md#install-and-launch) and sign in to Claude Code through its official client. Linux x86-64 with Claude Code 2.1.333 is the tested environment.

## Start and resume Claude Code

```sh
hypercomp claude
hypercomp claude -p "Run cargo test and identify the first failure"
hypercomp claude --mode observe
hypercomp claude --model claude-sonnet-5-5
```

The launcher defaults to `claude-sonnet-4-6` in `compact` mode. Set launcher options before agent arguments. An optional `--` ends launcher options. The launcher prints `HC_CLAUDE_SESSION` to stderr and passes it to Claude Code and its child processes. Hypercompact registers hooks through the native settings flag for the launched process.

Resume a saved session from the same working directory using the printed ID. To return to the original workflow, start a fresh native `claude` session.

```sh
HC_CLAUDE_SESSION='YOUR-HYPERCOMPACT-SESSION-ID' hc-claude resume
```

The hook recognizes direct `cargo build`, `cargo check`, and `cargo test` commands with simple arguments and an optional `2>&1`. It folds repeated build-lock progress lines and abbreviates complete passing Rust test suites while retaining the test names and summary. It preserves diagnostics and passes through unfamiliar output. A marker points to the original. Run `hc-claude show ID` or `hc-claude show ID --lines 2:41` using the original’s ID from the marker. Use `hc-claude stats` for the active session’s local counters.

## Filter a local log

```sh
export HC_CLAUDE_SESSION="$(hc-claude init --writer filter --model claude-sonnet-4-6 --mode compact)"
hc-claude filter < cargo-output.log
```

Keep the original command’s exit status separately. The filter reports its own exit status. The example below checks byte-for-byte recovery without a provider request.

```sh
(
  set -eu
  work=$(mktemp -d)
  cd "$work"
  export HC_CLAUDE_STATE_DIR="$work/state"
  HC_CLAUDE_SESSION=$(hc-claude init --writer filter --model claude-sonnet-4-6 --mode compact)
  export HC_CLAUDE_SESSION
  python3 -c 'print("    Blocking waiting for file lock on build directory\n" * 100 + "warning: example")' > original.log
  hc-claude filter < original.log > view.log
  reference=$(sed -n 's/.*hc-claude show \([0-9a-f]*\)\].*/\1/p' view.log)
  test -n "$reference"
  hc-claude show "$reference" > recovered.log
  cmp original.log recovered.log
  wc -c original.log view.log recovered.log
  printf '%s\n' "$work"
)
```

## Messages API

Use your own `ANTHROPIC_API_KEY`. Each `request` makes one attempt against the official billed Messages endpoint. The application owns its history and executes its own tools.

```sh
export HC_CLAUDE_SESSION="$(hc-claude init --writer api --model claude-sonnet-4-6 --mode compact)"
printf '%s\n' '{"model":"claude-sonnet-4-6","max_tokens":64,"messages":[{"role":"user","content":"Reply OK"}]}' |
  hc-claude request > response.json
hc-claude report < response.json
hc-claude stats
```

Append the assistant’s original content and put all corresponding `tool_result` blocks at the start of the next user message. The adapter reuses any stored view when it recognizes a replay. Use the provider’s resolved model ID for compaction. A different resolved model prevents attribution of new projectable outputs.

| Option | Use |
| --- | --- |
| `--cache auto --ttl 5m`, `--cache system --ttl 1h` | Apply automatic caching or mark the last static system text block. |
| `--context summarize` | Request a signed native summary. Put the returned block first in the next history and keep retained turns in order. |
| `--context threshold --threshold 150000` | Request native threshold compaction. The minimum supported threshold is 50,000. |
| `--context clear --threshold 30000 --min-clear 5000 --exclude-tools Read,Edit` | Ask the API to clear eligible tool results while retaining the specified tools locally and in the application’s full history. |
| `--defer-tools lookup,search` | Mark named application tools for deferred loading. Declare native Tool Search in `tools` first. |
| `--programmatic-tools lookup` | Allow the supplied native code-execution tool to call the named application tool. The application returns the exact result and handles the container association. |
| `--beta VALUE[,VALUE]` | Pass documented Anthropic beta headers. In observe mode, pass `compact-2026-09-04` when continuing an on-demand signed summary. |

Use a new session when comparing settings. The provider determines which features each model supports. [Claude model and API design](claude-compaction.md)

## Local state

State lives under `$XDG_STATE_HOME/hypercompact/claude` or `~/.local/state/hypercompact/claude`. Set `HC_CLAUDE_STATE_DIR` to an absolute path to isolate a test. A session has a 64 MiB quota, matches the canonical workspace, and expires 24 hours after its last close. The next create or close cleans expired sessions. Originals can contain credentials or project data. The manifest and files are private to the local OS account. To remove a closed session immediately, delete its ID subdirectory. Start a fresh conversation if the previous one depended on deleted originals.

## Verification and measurement

```sh
go test -race ./...
go vet ./...
go build -o bin/hc-claude ./cmd/hc-claude
python3 tests/claude_code_smoke.py ./bin/hc-claude
python3 tests/claude_code_smoke.py "$(command -v hypercomp)"
```

The smoke uses Claude Code 2.1.333, a temporary home, fake credentials, and a loopback Messages server. Its seven requests compare native Claude Code, observation, and active compaction. The result in the native and observe runs was **5,423 bytes**. The compact view was **261 bytes**, and recovery matched the native output byte for byte. This measures the Bash text Claude Code sent to the fixture. Claude Code can normalize whitespace independently of Hypercompact. [Smoke test](../tests/claude_code_smoke.py)

The opt-in API canaries use at most four billed requests per invocation. The tool case checks an exact answer against a fixed diagnostic. The cache case moves a breakpoint by 19 or 20 blocks and reports provider counters. Each requires a real key and `--allow-billed`.

```sh
python3 tests/claude_api_eval.py ./bin/hc-claude --case tool --allow-billed
python3 tests/claude_api_eval.py ./bin/hc-claude --case cache --allow-billed
```

The repository records local verification. Credentials are required to measure billed savings, real model output, and cache performance against the provider. [Evaluation protocol](compaction-evaluation.md)
