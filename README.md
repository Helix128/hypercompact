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

Or install prebuilt binaries from [GitHub Releases](https://github.com/Helix128/hypercompact/releases) without Go using [scripts/install-release.sh](scripts/install-release.sh):
`./scripts/install-release.sh` (supports `--dry-run`, `HYPERCOMPACT_VERSION`, and `HYPERCOMPACT_INSTALL_DIR`).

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

In local tests, Hypercompact reduced compacted tool output by **63.86%** and recovered every original exactly. In single-command Claude comparisons, all tasks passed (`8/8`) and Hypercompact used **21.1% fewer input tokens** with Opus 5.5 and **21.5% fewer** with Sonnet 5.5. In 4–6 turn long sessions on Sonnet 5.5, Hypercompact cut total estimated API cost by **34.1%** (`$0.2200` hooks + skill vs. `$0.3339` native) and up to **53.6%** on 6-turn multi-tool triage. [See the results and trade-offs](docs/benchmark-costs.md).

![Matched tool-output comparisons with task passes, input tokens and estimated API cost.](docs/assets/benchmark-tools.png)

## Optional response skill

The [Hypercompact skill](skills/hypercompact/SKILL.md) guides concise, complete responses and complements the tool-output hooks. In matched skill evaluations, it passed **8/8** on Opus 5.5 (**60.5% fewer output tokens** vs native) and Sonnet 5.5 (**38.6% fewer**), and combining hooks + skill achieved the lowest cost on 6-turn multi-tool triage. [See the response skill results](docs/benchmark-costs.md#response-skills). It uses model-specific prompting guidance when the model is known and a general approach otherwise.

To make the skill available in a project, copy `skills/hypercompact` into `.agents/skills/` for Codex or `.claude/skills/` for Claude Code. Start a new agent session and ask it to use the Hypercompact skill. [Skill installation](https://developers.openai.com/api/reference/cli)

## Optional launch modes

- **Claude hooks for one run.** `hypercomp claude --mode compact` supplies temporary hook settings. Use `--mode observe` to collect counters while Claude receives the original output. [Claude Code guide](docs/claude-usage.md#try-the-hooks-for-one-run)
- **Codex API relay.** `hypercomp codex --profile api --mode compact -- exec "Run the tests"` starts a local Responses API relay for an API-key session. The relay measures provider usage and can compact eligible Cargo output. [Relay reference](docs/proxy.md)

## Documentation

- [Hooks and plugins](docs/hooks-cli.md) for setup, recovery, and local state.
- [Architecture](ARCHITECTURE.md) and the [compaction pipeline](docs/compaction-pipeline.md) for how tool results move through Hypercompact.
- [Benchmarks](docs/benchmark-costs.md) for results, examples and cost estimates. [Evaluation](docs/compaction-evaluation.md) covers future testing and related research.
- [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [GPL 3.0](LICENSE)
