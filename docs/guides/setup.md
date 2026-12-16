# Set up Hypercompact

[Hypercompact](../../README.md) · [Documentation](../README.md) · [Alternatives](../alternatives.md)

## Linux

The [quick install](../../README.md#install-and-launch) configures installed clients for your account. To install the Linux binary first and choose the scope yourself, run the following commands.

```sh
curl -fsSL https://raw.githubusercontent.com/Helix128/hypercompact/main/scripts/install-release.sh | HYPERCOMPACT_SKIP_SETUP=1 sh
export PATH="$HOME/.local/bin:$PATH"
```

Choose one of these examples. For project scope, run the command from the repository root.

| Goal | Command |
| --- | --- |
| Configure all installed clients | `hypercomp install` |
| Configure only Claude Code | `hypercomp install claude` |
| Configure only OpenCode | `hypercomp install opencode` |
| Configure only Codex in this repository | `hypercomp install codex --scope project` |
| Measure eligible output and keep it unchanged | `hypercomp install --mode observe` |

Run `hypercomp hooks status` to check registration and restart the client. The status summary omits some lifecycle events. See the [event table](../reference/hooks-cli.md#supported-hook-surfaces) for the full list. To remove a project registration, use the same target and scope, for example `hypercomp hooks uninstall codex --scope project`.

## Windows

On Windows, run this in PowerShell for a release with Windows assets. The installer uses OpenSSL 3 (also available with Git for Windows) to verify the signed checksums. [OpenSSL Ed25519 verification](https://docs.openssl.org/3.0/man1/openssl-pkeyutl/#ed25519-and-ed448-algorithms)

```powershell
Invoke-WebRequest -UseBasicParsing https://raw.githubusercontent.com/Helix128/hypercompact/main/scripts/install-release.ps1 -OutFile "$env:TEMP\hypercompact-install.ps1"
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$env:TEMP\hypercompact-install.ps1"
$env:Path = "$env:LOCALAPPDATA\Hypercompact\bin;$env:Path"
hypercomp --version
```

Add `%LOCALAPPDATA%\Hypercompact\bin` to your user `Path` to use `hypercomp` from future terminals. Pass `-Version <tag>` to install a specific Windows release or `-SkipSetup` to leave client configuration alone.

## Antigravity

Run `hypercomp install agy` for your account or add `--scope project` for the current repository. The plugin wraps eligible `run_command` calls and may prompt for approval. The activity badge reports bytes. Check the [plugin paths](../reference/hooks-cli.md#supported-hook-surfaces) if the client does not pick up the change.

## Update or build from source

Run `hypercomp update` to pull the latest release on your selected channel.

Choose one update channel.

```sh
hypercomp update channel stable
hypercomp update channel nightly
```

`hypercomp update` defaults to stable. Both channels use the bundled Go updater to verify the Ed25519 signature on the checksum list and check the archive's SHA-256 against the selected release's `checksums.txt` before installing. To install a specific release, use `hypercomp update --version <tag>` or pass `HYPERCOMPACT_VERSION` to the installer.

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

## How recovery works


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

## What gets compacted

Hypercompact folds repetitive build logs, passing test runs (even inside a failing suite, while keeping every failure and stack trace), search results, JSON payloads, and web navigation boilerplate.

In Claude and Codex compact mode, eligible successful pytest and Vitest reports can share test-name prefixes and numeric ranges. Homogeneous JSON arrays can share columns. An identical passing report from another call in the same session can link to the earlier original when the cache and recovery cost estimate favors the shorter view.

It leaves non-test failures, diffs, file readers such as `cat` and `sed`, raw-output flags (`--nocapture`, `--verbose`), and interactive commands untouched. A folded view also has to save at least 512 bytes and 20%, otherwise the original goes through unchanged. See the [compaction pipeline](../architecture/compaction-pipeline.md) for the exact rules.

## Optional response skill

The [Hypercompact skill](../../skills/hypercompact/SKILL.md) works on the other side of the conversation. The hooks shorten what the model reads, and the skill keeps what it writes concise and complete.

In matched skill evaluations it passed 8/8 on both models, with 60.5% fewer output tokens than native on Opus 5.5 and 38.6% fewer on Sonnet 5.5. Combined with the hooks, it gave the lowest cost on 6-turn multi-tool triage. The skill uses model-specific prompting guidance when it knows the model, and a general approach otherwise. More details in [skill results](../benchmarks/results.md#response-skills).

To enable it in a project, copy `skills/hypercompact` into `.agents/skills/` for Codex or `.claude/skills/` for Claude Code, then ask the agent to use the Hypercompact skill.

## Optional launch modes

To test Claude hooks for a single session without changing persistent settings (see the [Claude Code guide](../guides/claude.md#try-the-hooks-for-one-run)):

```sh
hypercomp claude --mode compact
```

To run Codex against a loopback Responses API relay for an API-key session (see the [relay reference](../reference/proxy.md)):

```sh
hypercomp codex --profile api --mode compact -- exec "Run the tests"
```

Set `HC_ROUTER=1` to enable the experimental candidate router. The Codex API launcher also accepts `--router`. The router compares additional versioned views using protected-invariant and cost checks. [Context router status](../architecture/context-router.md)

Claude hooks and `hypercomp exec` also offer an optional Haiku fallback. In compact mode with the router enabled, set `HC_AI_FALLBACK=1` and `ANTHROPIC_API_KEY` to let eligible tool output that stays literal go to Anthropic. The default path stays local.

## Reproduce the local benchmark

On Linux with Python 3, build and run the benchmark locally. The harness generates synthetic fixtures, sends Claude and Codex hook payloads, and checks recovery with `show`. Timing varies by machine. [Benchmark harness](../../tests/hooks_bench.py)

```sh
go build -o /tmp/hypercomp ./cmd/hypercomp
python3 tests/hooks_bench.py /tmp/hypercomp
```

For the baseline comparison, build the binary from commit `b869f3e` in a separate checkout and pass its path to the same harness. [Comparison results](../benchmarks/results.md#local-native-hook-comparison)
