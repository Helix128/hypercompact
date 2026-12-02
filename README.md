# Hypercompact

Hypercompact reduces repetitive output shown to coding agents while keeping the exact original available for recovery. It uses each agent's supported hook interface or, for Codex API-key sessions, an opt-in local Responses API relay.

## Supported integrations

| Integration | How it works | Launch or setup |
| --- | --- | --- |
| Claude Code | Native lifecycle hooks compact eligible tool output after a tool finishes. | `hypercomp claude` |
| Codex CLI | Native hooks wrap eligible build and test commands. The API profile can instead compact attributed Responses API tool output through `hc-proxy`. | `hypercomp codex` or see [Codex API relay](docs/codex-usage.md) |
| Antigravity (`agy`) | Official plugin hooks handle eligible command output. | `hypercomp hooks install agy` |
| Codex API relay (`hc-proxy`) | Local, opt-in relay for Codex CLI API-key sessions. Native Codex sessions keep their normal connection and authentication. | `hypercomp codex --profile api --mode compact -- exec "Run tests"` |

## Quickstart

Install Go 1.24 or later and the agent CLI you plan to use. Clone the repository, then build and install the commands:

```sh
git clone https://github.com/Helix128/hypercompact.git
cd hypercompact
./install.sh
export PATH="$HOME/.local/bin:$PATH"
hypercomp hooks install all
hypercomp hooks status
```

The installer places `hypercomp`, `hc-hooks`, and `hc-proxy` in `~/.local/bin` without sudo. To use another destination, run `./install.sh /path/to/bin` and add that directory to `PATH`. Start an agent through `hypercomp` to enable its integration. The Codex API relay requires an API key such as `OPENAI_API_KEY`; native Codex does not.

## What changes

Hypercompact compacts eligible successful output such as repetitive build progress, passing test summaries, search results, structured JSON, and repetitive web output. It retains diagnostics in the compacted view and keeps outputs literal when no view meets the savings threshold. The exact original is stored in local session state and can be recovered with `hc-hooks show`.

Failing commands, diffs (`git diff` and `git show`), file readers (`cat`, `head`, `tail`, `sed`), interactive or terminal commands, multiline commands, heredocs, and background commands are passed through unchanged. Codex API relay compaction has a narrower scope: attributed successful `cargo build`, `cargo check`, and `cargo test` output.

Recover a complete original or a 1-based inclusive line range:

```sh
ref=0123456789abcdef0123456789abcdef
hc-hooks show "$ref"
hc-hooks show "$ref" --lines 20:60
```

## Measurements

The saved local benchmark covers 45 deterministic rows across Claude Code, Codex CLI, and Antigravity. Across 36 compacted rows, output fell from 303,376 to 112,413 bytes (62.95%); every original was recovered exactly. Nine control rows, including literal text, diffs, and failing tests, were unchanged. [Benchmark protocol and results](docs/hooks-cli.md#benchmarks) · [Raw measurements](docs/benchmarks/hooks-local-2026-12-01.json)

A separate Claude Code pilot used three synthetic tool workloads in six paired trials. All six Hypercompact tasks passed. It used 5.15% fewer input tokens than Caveman Wrap and 4.34% fewer than native Claude Code in that run. This narrow pilot did not measure billing or open-ended coding quality. [Pilot details](docs/caveman-benchmark.md)

## Documentation

- [Architecture](ARCHITECTURE.md)
- [Claude Code quickstart](docs/claude-usage.md)
- [Codex quickstart and API relay](docs/codex-usage.md)
- [Hooks CLI reference](docs/hooks-cli.md)
- [Compaction evaluation](docs/compaction-evaluation.md)
- [Proxy design and roadmap](docs/proxy.md)
- [Contributing](CONTRIBUTING.md)
- [Security](SECURITY.md)
- [GPL 3.0 license](LICENSE)
