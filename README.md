![Hypercompact with its mint HC monogram and a pattern of text lines shrinking from left to right](docs/assets/hc-hero.png)

# Hypercompact

Hypercompact shortens repetitive tool output for Claude Code, Codex CLI, Antigravity and OpenCode, and keeps the exact original on your disk so it can be recovered with `hypercomp show`.

## Install and launch

```sh
curl -fsSL https://raw.githubusercontent.com/Helix128/hypercompact/main/scripts/install-release.sh | sh
export PATH="$HOME/.local/bin:$PATH"
hypercomp status
```

For Claude Code, `hypercomp install claude` adds one folder of its own, `~/.claude/skills/hypercompact/`, and leaves your settings files alone. It asks `claude plugin list` whether that folder loads and, if it does not, adds its entries to `settings.json` and `.claude.json` instead; `--in-settings` and `--scope project` always do that. Entries are added to shared files without reformatting them, and `hypercomp uninstall` takes out only what Hypercompact wrote. Entries or files you edited stay and are named. That includes a Hypercompact server entry that already held more than an install writes, such as an `env` table in Codex's `config.toml`; subtables added after Hypercompact wrote the entry are removed with it while it still runs the same program, and Codex's approvals of its tools never count as an edit. If `~/.claude`, `~/.claude/skills` or the `hypercompact` folder in it is a link, or cannot be written to, nothing is made in that skills folder and nothing behind a link is removed: the entries go into the settings files, and `--skill` writes no file. A `hypercompact` folder there without a plugin is left alone; a plugin that is not current stops the install. If Hypercompact's own plugin is behind a link, `uninstall` names it and fails, and a full uninstall keeps the program. The same applies to Antigravity's plugin folder: what you add to its files stays and is named, and a file is removed only when nothing of yours is left in it. A private copy of each shared file, taken before the first change, is kept in Hypercompact's data folder until the file has been cleaned. Without `--mode`, a new install keeps the installed mode.

This is the Linux installer. For Windows, a single client or a single repository, see [install](https://helix128.github.io/hyperai/docs/compact/install/). Saved output may contain sensitive data; read [SECURITY.md](SECURITY.md) before using it on private work.

## Example

An illustrative view of a test run with 250 passing tests and one failure, as the agent reads it:

```text
tests/test_calc.py::test_regular_000 PASSED
[hypercompact: omitted 248 passing test lines (original lines 2-249); recover: hypercomp show 0123456789ab --lines 2:249]
tests/test_calc.py::test_regular_249 PASSED
FAILED tests/test_calc.py::test_vip_discount_exact - AssertionError: expected 80 got 100
```

In a local benchmark of synthetic Claude Code and Codex hook events (27 cases, 5 runs each, no model calls, earlier builds), output went from 221,953 to 55,534 bytes (74.98% smaller) with all originals recovered exactly, which measures output size rather than tokens or cost ([results](docs/benchmarks/results.md#local-native-hook-comparison)).

Hypercompact works on its own, and you can pair it with [Hypercoop](https://github.com/Helix128/hypercoop) to plan and review the changes your agent makes.

## Read more

- [Documentation](https://helix128.github.io/hyperai/docs/compact/): install, client guides, command reference and troubleshooting
- [Contributing](CONTRIBUTING.md) and [all repository documents](docs/README.md)
- [GPL-3.0 license](LICENSE)
