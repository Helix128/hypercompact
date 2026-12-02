# Hypercompact

Hypercompact reduces repetitive tool output in AI coding sessions and keeps the exact original available when the agent needs it.

## Install and launch

Install [Go 1.24 or later](https://go.dev/dl/) and the agent CLI you want to use. From a terminal on Linux or WSL:

```sh
gh repo clone Helix128/hypercompact
cd hypercompact
./install.sh
hypercomp claude
```

The repository is private. If you already have a checkout, start with `./install.sh`. It installs `hypercomp` and `hc-claude` into `~/.local/bin` without sudo. Add that directory to your PATH if needed:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

Use `./install.sh /path/to/bin` to choose another directory. To update, run `git pull` and then `./install.sh` again. To uninstall, remove the two installed commands. The [storage guide](docs/claude-usage.md#local-state) explains how to remove saved sessions.

| Command | What it does |
| --- | --- |
| `hypercomp claude` | Launches Claude Code with compaction enabled and defaults to `claude-sonnet-4-6`. Claude Code uses its usual sign-in. |
| `hypercomp claude -p "Run the tests"` | Passes Claude Code arguments through. |
| `hypercomp claude --model claude-sonnet-5-5 --mode observe` | Chooses a model and observes eligible output without replacing it. Put launcher options before agent arguments. |
| `hypercomp codex` | Launches native Codex. The Codex integration currently has a transport smoke test. |
| `hypercomp --help` | Shows supported agents and launcher options. |

Claude compaction currently targets recognized Cargo progress and complete passing Rust test suites. The original remains available through `hc-claude show`. A local test with Claude Code 2.1.333 measured 5,423 bytes of tool output before compaction, 261 bytes after, and 5,423 bytes after recovery. Live token savings and task quality still need measurement. [Test method and results](docs/claude-usage.md#verification-and-measurement)

## Documentation

- [Claude quickstart, examples, recovery and verification](docs/claude-usage.md)
- [Claude command reference and troubleshooting](docs/claude-reference.md)
- [Claude API design and model behavior](docs/claude-compaction.md)
- [Shared compaction pipeline](docs/compaction-pipeline.md)
- [Codex transport and compaction design](docs/codex-compaction.md) and [hc-proxy roadmap](docs/proxy.md)
- [Benchmark protocol and published evidence](docs/compaction-evaluation.md)
- [Skill indexing design](docs/hc-skills.md) and [research notes](docs/research.md)
