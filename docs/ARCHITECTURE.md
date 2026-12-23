---
schema_version: 1
kind: spec
id: architecture
required_sections:
  - Stack
  - Directory Structure
  - Data Model
  - API/CLI Contracts
---
## Stack

Go 1.24 (run through `mise x go@1.24.13 -- go`), stdlib only plus existing deps, Python 3 scripts for evals, GitHub Actions CI. Hexagonal layout: domain, application, adapters, composition roots. Full detail in the root `ARCHITECTURE.md`.

## Directory Structure

- `cmd/hypercomp`: composition root.
- `internal/domain/{compact,evidence,policy,session,skills,trajectory}`: pure logic, no I/O.
- `internal/application/{hooks,proxy,update}`: use cases behind interfaces.
- `internal/adapters/{cli,protocol,storage,installer,release,runner,httpproxy,hookenv}`: edges.
- `tests/`: Python evals and smoke tests. `docs/`: guides, benchmarks, research.
- Boundary rule: domain imports nothing from adapters; adapters never import each other except through application interfaces and `hookenv`.

## Data Model

Session store (`storage/fs`) holds verified originals keyed by short ID plus per-session state and statistics. Folded views are deterministic functions of the original and a versioned codec (`codec/v1/*`). A `codec/v2` must read v1 originals and never invalidate existing store entries.

Client setup (`adapters/installer`) prefers a folder that belongs to Hypercompact: the OpenCode plugin file, the Antigravity plugin folder, and for Claude Code a skills-directory plugin. Where a client only reads a shared file, the installer edits its text at the offsets of its own entries and never re-encodes the document. One function does every shared edit: copy once, edit, compare the parsed documents, replace atomically. For that comparison the installer, and only it, imports `github.com/BurntSushi/toml`, which `internal/arch_test.go` allows as the one dependency besides `golang.org/x/sys`: the user's Codex `config.toml` has to be parsed before and after the edit, and the standard library has no TOML parser.

The editor lives in `jsonedit.go` and the shared edit in `shared.go`; `claude.go` owns the plugin folder. Only entries shaped exactly as a release wrote them are changed or removed; a Codex entry with further subtables is changed only when the private copy shows that an install wrote the entry and they came later and it still runs the program being installed or removed; no copy never shows that. Antigravity's plugin files (`agy.go`) are written and removed whole only while they hold nothing but what a release wrote; otherwise they are edited like shared files. A skills folder behind a link, or one that cannot be written to, takes no new files, and only a plugin there counts as a registration. Nothing behind a link is removed, and our plugin there fails the uninstall, which keeps the program. The private copy under `<state>/hypercompact/backups` (with an `.absent` marker for a file that did not exist) is also the record of which files and groups Hypercompact created. Codex `config.toml` is edited line by line: our table, its subtables and the marker comments are ours, everything else stays.

Full uninstall removes every client setup (one failure does not stop the others, but keeps the program), then the program, and only then, with `--purge`, the stored sessions. Purge deletes by the file names the session store writes, in the hooks and relay state folders, never through a link; folders named by `HC_HOOKS_STATE_DIR` or `HC_CODEX_STATE_DIR` stay.

## API/CLI Contracts

- `hypercomp` subcommands: hooks, proxy, install, uninstall, update, status, doctor, show, search, around, facts, stats, sessions, handle, exec, skills, claude, codex, agy, opencode, version. The MCP server `hypercompact-skills` exposes `skill_search` and `skill_open`, and `artifact_evidence` when started with `--evidence-workspace` (`internal/adapters/protocol/mcp/server.go:202-203`). Behavior and flags stay backward compatible unless a task explicitly records a breaking change in the README.
- `hypercomp show <id> [--lines A:B]` returns exact original bytes.
- MCP server `hypercompact-skills`: see the tools listed above.
- Hook responses are valid JSON for the target client on every code path, including errors.

### Semantic fallback

`internal/domain/compact/semantic.go` declares the summarizer port. `internal/adapters/anthropic/` implements it using the Messages API and `net/http`. Raw eligible tool output goes to Anthropic only after explicit opt-in in the future hooks and exec integration. The client uses a fixed model and endpoint and validates bounded input and responses.

Application projection will call the port after deterministic selection and before publication. Session storage releases its writer lock during summarization and revalidates the session, call identity, and history at commit. It commits the original, its hash, the local recovery ref, and the verified view together. The versioned kind carries the view digest so older readers can preserve it as an unknown codec while recovering the original. Replay uses the saved bytes. Session metadata records attempt outcomes. Claude PostToolUse and exec enable this path only in compact mode with the router enabled, `HC_AI_FALLBACK=1`, and a nonempty `ANTHROPIC_API_KEY`. Hook stats display all five outcome fields once a session has recorded an attempt.

### Native Windows

Keep Windows-specific filesystem locking, console handling and executable replacement in adapters. Keep the session data format and signed release manifest shared across platforms. Windows archives use the existing tar.gz convention and contain hypercomp.exe. The Windows installer verifies the Ed25519 signature before extracting. Windows file locks use [LockFileEx](https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-lockfileex). CI uses the [GitHub-hosted Windows runners](https://docs.github.com/en/actions/reference/runners/github-hosted-runners).

## HyperAI documentation

Keep the public entry point focused on recovery, local defaults and optional integration. Link dedicated setup, reference, comparison and benchmark pages.

## Recoverable context and repeated results

Use existing hook session keys and local evidence. Claude PreCompact accepts plain text guidance. Both clients resume through SessionStart with source compact. PostCompact records lifecycle state without depending on undocumented output fields. Limit restored data to trusted structural facts, use the native summary for intent, decisions and task state, and never copy transcript text into instructions. Keep AGY unchanged.
Use deterministic projections in domain/compact for successful suites and structured records. Preserve original evidence and existing gates. In the session store, deduplicate only verified fresh, eligible results with stable identifiers. Keep saved presentations immutable and reuse the existing pricing policy to weigh future reads against recovery. Measure on local simulated hooks, with no live model dependencies.

T032 and T033 supply pure compact.PassingGroups and compact.JSONColumns functions with (original, id, recoverCmd string) (string, bool). T036 selects them on fresh projections only, with separate codec IDs for replay. T034 can use complete green suite grammar to prove success and must exclude mixed outputs. T031 restores recent references and exit codes, without new shared storage.

## OpenCode

OpenCode has no command hooks, so `hypercomp install opencode` writes a dependency-free server plugin (`hypercompact.js`) into the global or project `plugins/` directory. The plugin forwards tool `execute.after`, session `context` and `compaction` events as JSON to `hypercomp handle opencode` and applies the returned content. `protocol/opencode` owns the event format and reuses the shared policy and projection path. The plugin also adds the `hypercompact-skills` MCP server through an MCP transform when none is configured, so the installer never edits JSONC config files. If SessionStart fails in the first `context` call of a session, the plugin retries it once, except after a timeout. It caches the result per session ID, even when it is empty. It ignores `execute.after` events without a string `tool`. The Responses proxy counts a `tools_change_warnings` stat when a request's `tools` differ from the pinned ones; the count never rejects a request and `tools` stay outside `PolicyDigest`.
