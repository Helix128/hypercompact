![Hypercompact with its mint HC monogram and a pattern of text lines shrinking from left to right](docs/assets/hc-hero.png)

**Hypercompact** cuts token waste for **Claude Code**, **Codex CLI**, and **Antigravity** without throwing information away.

Test runs, build logs, search hits, and web pages are mostly noise. Hypercompact folds that noise before the model pays to read it and saves the exact original on disk. When the agent needs something that was skipped, it asks for just that slice instead of running the command again. Skills load the same way: only the sections a task needs, through the CLI and MCP.

[Install](#install-and-launch) · [See an example](#example) · [Benchmarks](#benchmarks) · [Documentation](#documentation)

<h2 id="install-and-launch"><img alt="Install and launch" src="docs/assets/headings/h2-install-and-launch.svg" height="44"></h2>

Hypercompact builds for Linux and native Windows on x64 and ARM64. Check [GitHub Releases](https://github.com/Helix128/hypercompact/releases) for assets on a specific tag.

On Linux, install the latest stable build:

```sh
curl -fsSL https://raw.githubusercontent.com/Helix128/hypercompact/main/scripts/install-release.sh | sh
```

On Windows, run this in PowerShell once a release has Windows assets. The installer uses OpenSSL 3 (also available with Git for Windows) to verify the signed checksums. [OpenSSL Ed25519 verification](https://docs.openssl.org/3.0/man1/openssl-pkeyutl/#ed25519-and-ed448-algorithms)

```powershell
Invoke-WebRequest -UseBasicParsing https://raw.githubusercontent.com/Helix128/hypercompact/main/scripts/install-release.ps1 -OutFile "$env:TEMP\hypercompact-install.ps1"
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$env:TEMP\hypercompact-install.ps1"
$env:Path = "$env:LOCALAPPDATA\Hypercompact\bin;$env:Path"
hypercomp --version
```

Add `%LOCALAPPDATA%\Hypercompact\bin` to your user `Path` to use `hypercomp` from future terminals. Pass `-Version <tag>` to install a specific Windows release or `-SkipSetup` to leave client configuration alone.

Choose a release channel when updating an existing installation:

```sh
hypercomp update channel stable
hypercomp update channel nightly
```

`hypercomp update` defaults to stable. Both channels use the bundled Go updater to verify the Ed25519 signature on the selected release's `checksums.txt` and check the archive's SHA-256 before installing. To install a specific release, use `hypercomp update --version <tag>` or pass `HYPERCOMPACT_VERSION` to the installer.

Both installers also run `hypercomp install`, which registers the hooks across your installed clients. On Linux, set `HYPERCOMPACT_SKIP_SETUP=1` to skip that step, or run it again later with `hypercomp install`.

On Linux, add `$HOME/.local/bin` to your `PATH` if it isn't there yet, then open `claude`, `codex`, or Antigravity as usual.

If you only want one client configured, pass its name (`claude`, `codex`, or `agy`):

```sh
hypercomp install claude
```

To keep the hook config inside the current repository instead of your home directory, add `--scope project`:

```sh
hypercomp install --scope project
```

To measure how much output would be compacted without changing what the agent sees, use `--mode observe`:

```sh
hypercomp install --mode observe
```

When a new release ships, pull it with:

```sh
hypercomp update
```

<details>
<summary>Build from source instead (requires Go 1.24+)</summary>

Clone the repository:

```sh
git clone https://github.com/Helix128/hypercompact.git
```

On Linux, build and install the binary into your local bin directory:

```sh
cd hypercompact && ./install.sh
```

On Windows, build from the checkout and register the hooks:

```powershell
Set-Location hypercompact
$bin = "$env:LOCALAPPDATA\Hypercompact\bin"
New-Item -ItemType Directory -Force -Path $bin | Out-Null
go build -o "$bin\hypercomp.exe" ./cmd/hypercomp
$env:Path = "$bin;$env:Path"
hypercomp install
```

</details>

For client-specific setup, see the [Claude Code guide](docs/guides/claude.md), the [Codex CLI guide](docs/guides/codex.md), and the [Hooks CLI reference](docs/reference/hooks-cli.md).

<h2 id="example"><img alt="Example" src="docs/assets/headings/h2-example.svg" height="44"></h2>

Say `pytest -v` prints 250 passing tests before one failure.

**Before**, what the tool prints:

```text
tests/test_calc.py::test_regular_000 PASSED
tests/test_calc.py::test_regular_001 PASSED
... (247 more passing lines) ...
tests/test_calc.py::test_regular_249 PASSED
FAILED tests/test_calc.py::test_vip_discount_exact - AssertionError: expected 80 got 100
```

**After**, what your agent sees:

```text
tests/test_calc.py::test_regular_000 PASSED
[hypercompact: omitted 248 passing test lines (original lines 2-249); recover: hypercomp show 0123456789ab --lines 2:249]
tests/test_calc.py::test_regular_249 PASSED
FAILED tests/test_calc.py::test_vip_discount_exact - AssertionError: expected 80 got 100
```

The failure is untouched; only the passing lines are folded.

<h3 id="how-recovery-works"><img alt="How recovery works" src="docs/assets/headings/h3-how-recovery-works.svg" height="32"></h3>

```mermaid
flowchart LR
    Out["Tool output"] --> Check{"Eligible & saves\n>= 512 B and 20%?"}
    Check -- "No" --> Lit["Send original as-is"]
    Check -- "Yes" --> Save["Save exact original\non disk (0600)"]
    Save --> Fold["Send folded view +\nrecovery pointer"]
    Fold -. "If agent needs more" .-> Rec["facts / search / around / show\nor MCP artifact_evidence"]
```

You never have to memorize or type the hash. The `hypercomp show <id> --lines A:B` pointer sits right inside the output the model reads. On a later turn, the agent can fetch that exact range, or inspect the saved artifact progressively with `hypercomp facts`, `search`, `around`, and the opt-in read-only MCP evidence tool instead of re-running the suite.

To see how much was compacted and how many bytes it saved in your workspace, run:

```sh
hypercomp hooks stats
```

<h3 id="what-gets-compacted"><img alt="What gets compacted" src="docs/assets/headings/h3-what-gets-compacted.svg" height="32"></h3>

Hypercompact folds repetitive build logs, passing test runs (even inside a failing suite, while keeping every failure and stack trace), search results, JSON payloads, and web navigation boilerplate.

It leaves non-test failures, diffs, file readers such as `cat` and `sed`, raw-output flags (`--nocapture`, `--verbose`), and interactive commands untouched. A folded view also has to save at least 512 bytes and 20%, otherwise the original goes through unchanged. See the [compaction pipeline](docs/architecture/compaction-pipeline.md) for the exact rules.

<h2 id="benchmarks"><img alt="Benchmarks" src="docs/assets/headings/h2-benchmarks.svg" height="44"></h2>

Local `v0.2.0` recovery checks shrank compacted tool output by 63.86% (`221,952` to `80,211` bytes), with 100% exact recovery and a 9.30 ms median latency. In the local 7-arm matrix (`o200k_base`, zero paid API calls), the opt-in router cut input tokens from `105,053` (`native`) to `2,867` (`token-router`) and `3,712` (`full-router`).

Live Claude runs compared `v0.1.7` and `v0.2.0` on December 3, 2026. Single-command setups passed 8/8 on both models:

| Model | Estimated cost, `v0.2.0` | `native` | vs. `native` | vs. `v0.1.7` |
| --- | --- | --- | --- | --- |
| Opus 5.5 | `$0.1870` | `$0.3355` | 44.2% lower | 7.8% lower |
| Sonnet 5.5 | `$0.0855` | `$0.1635` | 47.7% lower | 11.6% lower |

In 5-scenario long multi-turn Sonnet 5.5 sessions, `v0.2.0` with MCP passed 4/5 at `$0.2420`, which is 36.4% below `native`'s `$0.3805` at 3/5. On Codex `gpt-6.2-sol` it matched `native` at 2/5 with about 14% to 17% lower estimated cost. In the December 2, 2026 Caveman comparisons (4 to 6 turn Sonnet 5.5 sessions), estimated API cost dropped 40.7%: `$0.1980` with hooks and skill versus `$0.3339` native, and 29.4% below Caveman full.

Caveats: estimated USD prices cache writes at the 1-hour TTL (subscription); on the API's 5-minute default the same runs would be roughly 26–33% cheaper. The local matrix counts `o200k_base` tokens, which underestimates Claude tokens. Sample sizes are small and the differences are not statistically significant. The Hypercompact arms use `hypercomp claude --mode compact`, not an installed configuration.

See [results and trade-offs](docs/benchmarks/results.md) for all tables, per-attempt traces, and the `v0.1.7` vs. `v0.2.0` comparison.

![Matched tool-output comparisons with task passes, input tokens and estimated API cost.](docs/assets/benchmark-tools.png)

<h2 id="optional-response-skill"><img alt="Optional response skill" src="docs/assets/headings/h2-optional-response-skill.svg" height="44"></h2>

The [Hypercompact skill](skills/hypercompact/SKILL.md) works on the other side of the conversation. The hooks shorten what the model reads, and the skill keeps what it writes concise and complete.

In matched skill evaluations it passed 8/8 on both models, with 60.5% fewer output tokens than native on Opus 5.5 and 38.6% fewer on Sonnet 5.5. Combined with the hooks, it gave the lowest cost on 6-turn multi-tool triage. The skill uses model-specific prompting guidance when it knows the model, and a general approach otherwise. More details in [skill results](docs/benchmarks/results.md#response-skills).

To enable it in a project, copy `skills/hypercompact` into `.agents/skills/` for Codex or `.claude/skills/` for Claude Code, then ask the agent to use the Hypercompact skill.

<h2 id="optional-launch-modes"><img alt="Optional launch modes" src="docs/assets/headings/h2-optional-launch-modes.svg" height="44"></h2>

To test Claude hooks for a single session without changing persistent settings (see the [Claude Code guide](docs/guides/claude.md#try-the-hooks-for-one-run)):

```sh
hypercomp claude --mode compact
```

To run Codex against a loopback Responses API relay for an API-key session (see the [relay reference](docs/reference/proxy.md)):

```sh
hypercomp codex --profile api --mode compact -- exec "Run the tests"
```

Both commands also accept an opt-in cost-aware router (`--router` or `HC_ROUTER=1`, off by default) that scores versioned `codec/v1/*` representations against protected-invariant checks and anchored compaction checkpoints. See [context router status](docs/architecture/context-router.md).

Claude hooks and `hypercomp exec` also offer an optional Haiku fallback. In compact mode with the router enabled, set `HC_AI_FALLBACK=1` and `ANTHROPIC_API_KEY` to let eligible tool output that stays literal go to Anthropic. The default path stays local.

<h2 id="documentation"><img alt="Documentation" src="docs/assets/headings/h2-documentation.svg" height="44"></h2>

The full documentation map is in [docs/README.md](docs/README.md). Start with the [Claude](docs/guides/claude.md) or [Codex](docs/guides/codex.md) guides for setup, the [Hooks CLI](docs/reference/hooks-cli.md) and [relay](docs/reference/proxy.md) references for flags and commands, [Architecture](ARCHITECTURE.md), the [compaction pipeline](docs/architecture/compaction-pipeline.md), and [context router status](docs/architecture/context-router.md) for system design, [benchmarks](docs/benchmarks/results.md) and [evaluation](docs/benchmarks/evaluation.md) for measurements, or [context routing](docs/research/context-routing.md) for experimental notes.

[Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [GPL 3.0](LICENSE)
