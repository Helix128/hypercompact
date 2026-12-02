![Hypercompact with its mint HC monogram and a pattern of text lines shrinking from left to right](docs/assets/hc-hero.png)

Hypercompact folds repetitive tool output for coding agents and saves the exact original on disk. Recover the full output or just the lines you need.

[Install](#install-and-launch) · [See an example](#example) · [Benchmarks](#benchmarks) · [Documentation](#documentation)

## Install and launch

You need Go 1.24 or later and the client you want to use.

```sh
git clone https://github.com/Helix128/hypercompact.git
cd hypercompact
./install.sh
export PATH="$HOME/.local/bin:$PATH"
```

Install the hooks once, then open your client as usual.

| Client | Set up once | Start a session |
| --- | --- | --- |
| [Claude Code](docs/claude-usage.md) | `hypercomp hooks install claude` | `claude` |
| [Codex CLI](docs/codex-usage.md) | `hypercomp hooks install codex` | `codex` |
| Antigravity | `hypercomp hooks install agy` | Open Antigravity in its official client. |

The installer puts `hypercomp`, `hc-hooks`, and `hc-proxy` in `~/.local/bin`. Pass a directory to `./install.sh` to install elsewhere. The hooks default to user scope and compact mode. Use `--scope project` for one checkout or `--mode observe` to count eligible output while keeping it literal. [Hook setup and commands](docs/hooks-cli.md)

## Example

Here, a successful `cargo test` printed the same progress line 120 times. The hook folded the repetition, kept the warning, and attached a reference to the original.

```text
    Blocking waiting for file lock on build directory
[hypercompact: omitted 118 repeated progress lines, original lines 2-119; recover: hc-hooks show 0123456789abcdef0123456789abcdef]
    Blocking waiting for file lock on build directory
warning: unused import: std::io
```

### Recover output

Copy the command from the marker and run it in the same workspace. Add `--lines` to read an inclusive range starting at line 1.

```sh
hc-hooks show 0123456789abcdef0123456789abcdef --lines 20:60
```

Run `hypercomp hooks stats` to see how many results changed and how many bytes the hooks presented.

### What gets compacted

The hooks can shorten repetitive build output, passing test logs, search results, JSON, and web output. A view must save at least 512 bytes and 20%. Failed commands, diffs, file readers such as `cat` and `sed`, and interactive commands keep their original output. [Compaction pipeline](docs/compaction-pipeline.md)

## Benchmarks

| Run | Result |
| --- | --- |
| Local hook suite | **62.95% fewer bytes** across 36 compacted rows, from 303,376 to 112,413. All originals recovered exactly and all nine control rows kept their output. [Method and results](docs/hooks-cli.md#benchmarks) · [Raw data](docs/benchmarks/hooks-local-2026-12-01.json) |
| Claude Code pilot | **6 of 6 trials passed.** On those workloads, Hypercompact used 5.15% fewer input tokens than Caveman Wrap and 4.34% fewer than native Claude Code. [Pilot methodology and results](docs/caveman-benchmark.md) |

## Optional launch modes

- **Claude hooks for one run.** `hypercomp claude --mode compact` supplies temporary hook settings. Use `--mode observe` to collect counters while Claude receives the original output. [Claude Code guide](docs/claude-usage.md#try-the-hooks-for-one-run)
- **Codex API relay.** `hypercomp codex --profile api --mode compact -- exec "Run the tests"` starts a local Responses API relay for an API-key session. The relay measures provider usage and can compact eligible Cargo output. [Relay reference](docs/proxy.md)

## Documentation

- [Hooks and plugins](docs/hooks-cli.md) for setup, recovery, and local state.
- [Architecture](ARCHITECTURE.md) and the [compaction pipeline](docs/compaction-pipeline.md) for how tool results move through Hypercompact.
- [Evaluation](docs/compaction-evaluation.md) for the benchmark protocol and related research.
- [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [GPL 3.0](LICENSE)
