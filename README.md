# Hypercompact

Hypercompact reduces repetitive tool output in AI coding sessions and keeps the exact original available when the agent needs it.

## Install and launch

Install [Go 1.24 or later](https://go.dev/dl/) and the agent CLI you want to use. From a terminal on Linux or WSL:

```sh
gh repo clone Helix128/hypercompact
cd hypercompact
./install.sh
hypercomp hooks install all
```

The repository is private. If you already have a checkout, start with `./install.sh`. It installs `hypercomp`, `hc-proxy`, and `hc-hooks` into `~/.local/bin` without sudo. Add that directory to your PATH if needed:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

Use `./install.sh /path/to/bin` to choose another directory. To update, run `git pull` and then `./install.sh` again. To uninstall, remove the installed commands.

| Command | What it does |
| --- | --- |
| `hypercomp hooks install all` | Installs Hypercompact's official hooks for Claude Code, Codex CLI, and Antigravity (`agy`). |
| `hypercomp hooks status` | Shows hook installation status, mode, and official hook surface for all three agents. |
| `hypercomp hooks show ID [--lines FIRST:LAST]` | Recovers exact original output saved by hooks in the current workspace. |
| `hypercomp claude [--mode observe\|compact]` | Launches Claude Code directly, or injects ephemeral `hc-hooks` settings for `--mode`. |
| `hypercomp codex` | Launches native Codex with its official connection and auth. |
| `hypercomp codex --profile api --mode compact -- exec "Run tests"` | Routes API-key Responses traffic through `hc-proxy` for reversible shell output compaction. |
| `hypercomp agy [args]` | Launches unmodified Antigravity CLI (`agy`) or manages its official plugin hooks (`install`, `status`, `show`, `stats`). |
| `hypercomp --help` | Shows supported agents and launcher options. |

Hypercompact currently targets recognized Cargo progress and complete passing Rust test suites. Originals remain available through `hc-hooks show` (or `hc-proxy show` in API relay mode). A local test with Claude Code 2.1.333 measured 5,423 bytes of tool output before compaction, 261 bytes after, and 5,423 bytes after recovery. A live pilot used 5.15% fewer input tokens than Caveman Wrap across three synthetic tool workloads. [Live Caveman benchmark](docs/caveman-benchmark.md)

## Documentation

- [Claude quickstart, examples, recovery and verification](docs/claude-usage.md)
- [Claude command reference and troubleshooting](docs/claude-reference.md)
- [Claude API design and model behavior](docs/claude-compaction.md)
- [Shared compaction pipeline](docs/compaction-pipeline.md)
- [Official hooks CLI (`hc-hooks`) for Claude, Codex, and Antigravity](docs/hooks-cli.md)
- [Codex quickstart, relay usage, recovery and verification](docs/codex-usage.md)
- [Codex transport and compaction design](docs/codex-compaction.md) and [hc-proxy roadmap](docs/proxy.md)
- [Benchmark protocol and published evidence](docs/compaction-evaluation.md)
- [Skill indexing design](docs/hc-skills.md) and [research notes](docs/research.md)
