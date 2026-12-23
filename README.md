![Hypercompact with its mint HC monogram and a pattern of text lines shrinking from left to right](docs/assets/hc-hero.png)

# Hypercompact

Hypercompact shortens repetitive tool output for Claude Code, Codex CLI, Antigravity and OpenCode. It keeps the exact original on your disk, and `hypercomp show` recovers it.

[Documentation](https://helix128.github.io/hyperai/docs/compact/) · [Install guide](https://helix128.github.io/hyperai/docs/compact/install/) · [Daily use](https://helix128.github.io/hyperai/docs/compact/usage/) · [Benchmarks](https://helix128.github.io/hyperai/docs/compact/benchmarks/)

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/Helix128/hypercompact/main/scripts/install-release.sh | sh
export PATH="$HOME/.local/bin:$PATH"
hypercomp status
```

- **Systems:** Linux and Windows on x64 and ARM64. The command above is for Linux; Windows steps are in the install guide. There are no macOS releases.
- **Setup:** the command configures all four clients and keeps your own hooks and settings. Start a new client session afterwards.
- **Uninstall:** `hypercomp uninstall` asks first, then removes the setup from all clients and deletes the program. Entries you edited stay, and so do saved originals unless you add `--purge`.

## Example

An illustrative test run with 250 passing tests and one failure, as the agent reads it:

```text
tests/test_calc.py::test_regular_000 PASSED
[hypercompact: omitted 248 passing test lines (original lines 2-249); recover: hypercomp show 0123456789ab --lines 2:249]
tests/test_calc.py::test_regular_249 PASSED
FAILED tests/test_calc.py::test_vip_discount_exact - AssertionError: expected 80 got 100
```

## With Hypercoop

Hypercompact works on its own. Pair it with [Hypercoop](https://github.com/Helix128/hypercoop) to plan and review the changes your agent makes.

## More

[Security](SECURITY.md) · [Contributing](CONTRIBUTING.md) · [Repository documents](docs/README.md) · [GPL-3.0](LICENSE)
