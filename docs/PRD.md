---
schema_version: 1
kind: spec
id: prd
required_sections:
  - Objective
  - Scope
  - Out of Scope
  - User Stories
  - Edge Cases
  - Acceptance Criteria
---
## Objective

Polish Hypercompact to a release-grade state: better compaction ratio at equal or better fidelity, tested edges, hardened I/O and security paths, and accurate docs and CLI behavior. Aggressive scope: a `codec/v2` and package refactors are allowed when they measurably help.

## Scope

- Compaction quality in `internal/domain/compact` (codecs, invariants, cost policy) with measured fidelity and ratio.
- Unit tests for packages that have none: `cliargs`, `evidencecli`, `proxycli`, `hookenv`, `protocol/agy`, `protocol/codex`, `protocol/strictjson`, `runner`, `application/update`.
- Robustness and security: hooks, proxy relay, installer, updater, and the filesystem store under concurrency and malformed input.
- Docs and DX: README, ARCHITECTURE.md, CLI help and errors, CI, stale `.gitignore` entries.

## Out of Scope

- Any use of Antigravity from this agent (see AGENTS.md).
- New client integrations beyond Claude Code, Codex CLI, Antigravity and OpenCode.
- Changing the license or release channel policy.

## User Stories

- As an agent user, I get a shorter view of recoverable output, with exact recovery through `hypercomp show`. Savings are reported only from measured benchmarks.
- As a maintainer, I can change a package and tests catch regressions at its boundary.
- As an installer user, a bad config, a corrupt archive or a hostile hook payload fails safely.

## Edge Cases

- Empty, huge, binary, non-UTF-8 and ANSI-heavy tool output.
- Malformed or truncated hook JSON and Responses API bodies.
- Concurrent hook invocations on one session store.
- Checksum mismatch or missing asset on update.
- Existing v1 stored originals must stay recoverable.

## Acceptance Criteria

- AC-001: `go build ./...`, `go vet ./...` and `go test ./...` pass on main after every merged task.
- AC-002: Offline fidelity scorecard (`tests/fidelity_eval.py`) shows no recall regression, and aggregate fold ratio on the benchmark corpus does not worsen; improvements are recorded in `docs/benchmarks/results.md`.
- AC-003: Each previously untested package listed in Scope has table-driven tests covering success and at least two failure paths.
- AC-004: Fuzz or property tests exist for fold round-trip (original recoverable byte-exact) and for strict JSON parsing.
- AC-005: Store and session operations are race-free: `go test -race` passes on `storage/fs` and `application/hooks` including a concurrent-writers test.
- AC-006: Updater and installer reject checksum mismatch, path traversal in archives, and unwritable targets with a clear error and no partial install.
- AC-007: Hook and proxy entry points never panic on malformed input and never emit invalid JSON to the client.
- AC-008: ARCHITECTURE.md and README match the real package layout and CLI; no duplicate or dead references; `.gitignore` has no obsolete binaries.
- AC-009: CLI `--help` and error messages are consistent across subcommands and covered by tests.
- AC-010: CI runs build, vet, test and race on push, and python tests under `tests/`.
- AC-011: Add a pure summarizer port and a stdlib Haiku adapter. Use `claude-haiku-5-5`, 600 output tokens, an 80,000-byte input cap and a 3 s total deadline. Ask for verbatim paths, symbols, hashes, URLs and error codes without abbreviations or ellipses. Cover success and failure with local HTTP mocks.
- AC-012: A semantic view passes strict protected-invariant checks, includes a locally assigned evidence ref, and saves at least 512 bytes and 20% including that ref. Commit the original and exact view before publication and reuse the saved bytes on replay. Record attempts and terminal outcomes in session stats. A nil summarizer follows deterministic projection with no dependency on credentials.
- AC-013: For hooks and exec, try Haiku only when `HC_AI_FALLBACK=1`, `ANTHROPIC_API_KEY` is present, compact mode and the router are active, and a fresh eligible result remains literal at 6,144 to 80,000 bytes inclusive. Wait at most 3 s on first presentation and silently use the deterministic result on failure. Expose `ai_attempted`, `ai_accepted`, `ai_rejected_invariants`, `ai_rejected_savings` and `ai_failed_or_timeout`. Proxy and trajectory integration are outside this iteration.
- AC-014: Native Windows x64 and ARM64 builds support the CLI, persistent store, command execution and supported client integrations while Linux keeps its existing behavior.
- AC-015: CI runs Go tests and release smoke tests on Windows and Linux. Windows release archives contain hypercomp.exe and use the same signed checksums and verified update flow as Linux. README explains native Windows installation.

- AC-016: The English HyperAI README and guides explain independent installation, example, measured evidence with limitations, optional pairing and supported platforms. They do not list alternatives: useful ideas from other tools are built in or left out on purpose, so users need no other tool.
- AC-017: For manual and automatic compaction, Claude receives concise PreCompact summary guidance and both Claude and Codex receive bounded, session-local evidence via SessionStart source compact. Respect user focus, avoid duplicate injections and raw logs or secrets, retain failures safely, and preserve normal startup. Report installed events accurately.
- AC-018: Successful pytest and Vitest output can share repeated prefixes and numeric ranges while preserving identifiers, order, multiplicity, totals and exact recovery. Ambiguous, mixed or diagnostic results must keep existing protections.
- AC-019: Eligible homogeneous JSON tool records including MCP support a smaller columnar representation retaining keys, values, types, ordering and exact recovery. Reject ambiguous or lossy conversions and keep existing savings and literal guards.
- AC-020: Deduplicate identical successful results across distinct calls within one session with recoverable evidence. Protect failures, controls, session isolation and stable replay. Account for recovery cost and cache reuse in the decision, without rewriting history or remote calls.
- AC-021: Public guides describe shipped behavior, limitations and verification. Exercise real hook payloads locally, quantify before and after with controls and recovery, and distinguish estimated tokens from billing.
- AC-022: `hypercomp install opencode` installs a global or project OpenCode plugin that compacts eligible shell, search and MCP tool results through `hypercomp handle opencode`, registers the `hypercompact-skills` MCP server when the user has not configured one, adds the session recovery hint and compaction guidance, and records lifecycle counters. Install, uninstall, status, show, stats and sessions treat `opencode` like the other agents. Failures in the plugin or binary leave the original tool output unchanged.
- AC-023: Agents without shell access can recover folded results. `hypercomp skills mcp --evidence-workspace` accepts a relative directory, resolved against the server process working directory (OpenCode starts local MCP servers in the session workspace), with the same symlink and directory checks as an absolute one. When the OpenCode plugin registers `hypercompact-skills` itself it passes `--evidence-workspace .`, so `artifact_evidence` is available. The OpenCode session hint names `artifact_evidence` as the recovery path when shell is unavailable, and stays byte-identical across sessions and calls so it never breaks the prompt cache. Check: CLI flag tests, plugin generation test, hint stability test, docs.
- AC-024: Recent recovery references restored into session context are the most recently recorded ones, in recording order, not the lexicographically largest IDs. Duplicates are removed and the limit still applies. Check: a store test records more references than the limit with IDs whose lexical order differs from recording order, and asserts that the result keeps the last N in recording order.
- AC-025: The OpenCode plugin keeps the SessionStart hint per session ID instead of once per plugin setup, so one session's hint is never reused for another session if the hint ever becomes session-specific. Bytes for a given session stay stable across calls. A failed SessionStart is retried only as described in AC-026, never on a later call in the same session, so the system prompt does not change mid-session. Check: a plugin test drives two session IDs through one setup and asserts that each session receives its own SessionStart result and that repeated calls in a session are byte-identical. Concurrent first calls for one session share a single SessionStart and receive identical bytes, and the per-session map holds at most 256 sessions, dropping the oldest (it simply loads again). Check: a plugin test fires three concurrent first calls for one session and asserts one spawn and identical hints.
- AC-026: If the first SessionStart attempt for a session fails (spawn error, non-zero exit or non-JSON output; a timeout does not count), the OpenCode plugin retries once inside the same `context` call, before anything is added to the system prompt. A timeout is never retried, and later calls in that session never retry. Check: a plugin test with a fake binary that fails its first call and then succeeds shows the first session gets the hint on its first call after 2 spawns; a session whose binary always fails gets an empty hint on every call after exactly 2 spawns in total.
- AC-027: An OpenCode `execute.after` event without a string `tool` leaves the output unchanged and does not throw. Folding MCP servers added after plugin setup stays deferred: the OpenCode plugin docs readable today do not document `ctx.mcp`, so whether re-running `transform` after setup is free of side effects is unverified (outside measurement). Check: a plugin test sends an event with no `tool` and asserts no throw, no spawn and unchanged output.
- AC-028: The Responses proxy counts a `tools_change_warnings` stat when the canonical `tools` array of a request differs from the one pinned for the session. It re-pins when a new compaction boundary appears, keeps counting on later requests that still carry the same boundary, ignores key order, never rejects the request and never changes the `PolicyDigest`. Check: coordinator tests show 0 warnings for identical tools, 1 when tools change, 0 when the change comes with a new compaction boundary, 1 more when tools change later under the same boundary, 0 when only the key order differs, and a `PolicyDigest` that is byte-equal before and after.
- AC-029: `cache_hit_ratio` in session stats is cached input divided by the input of responses that reported a cached figure (`cache_reported_input_tokens`); responses without that figure do not lower it. Check: a proxy test with one reported turn (1000/2000) and one unreported turn yields 0.5.
- AC-030: The user manual lives on the HyperAI site and is not kept twice. The README says in under 45 lines what Hypercompact is, how to install it, one example and where to read more, with links to the site. Each user guide and reference page in `docs/guides/` and `docs/reference/` becomes a short page that links to its place on the site, so old links keep working. Nothing a user needs is lost: every fact of the old pages is on the site, in a contributor document, or listed as outdated or not yet released. `SECURITY.md`, benchmarks, research and design documents stay. This replaces the README and guide layout of AC-016. Check: every relative link and every site link in tracked Markdown resolves, the latter against a local build of the site, and the test suite passes.
- AC-031: What an agent asked to read stays whole, and nothing is shortened that the agent cannot get back. Results of `WebFetch`, `WebSearch`, `webfetch` and `websearch` are never changed, also when an older installed configuration still sends them to the hook, and new installs do not register the hook for them. In Claude Code, a `Grep`, `Glob` or `mcp__*` result is shortened only if the same agent has already run a `Bash` call in that session, because the recovery command needs a shell. The main conversation and each subagent (`agent_id`) are tracked apart, a successful, failed or ineligible `Bash` call all count, and when the state cannot be read or written the result stays whole. OpenCode keeps shortening search and MCP results, because its plugin always offers the `artifact_evidence` tool. State written by v1.2.0 loads. Check: hook tests cover both clients' web tools, a subagent with no shell, the same subagent after a `Bash` call, a subagent whose parent used `Bash`, an old matcher and unreadable state.
- AC-032: A shell command that ends in a plain `head` or `tail` filter, as in `npm test 2>&1 | tail -50`, is shortened like the command without the filter. Only `| head` and `| tail` at the end of the command with nothing but a line or byte count count as a filter. The rest of the command must be accepted by the existing rules and must not name a program that prints files or diffs (`cat`, `head`, `tail`, `sed`, `nl`, `bat`, `xxd`, `hexdump`, `base64`, `diff`, `show`) anywhere, also in quotes. Everything else is decided exactly as before. Check: table tests in `internal/domain/policy` for accepted and rejected forms, and a hook test that a filtered command keeps its exit status and its error lines.
- AC-033: A failure message is not hidden inside a fold of similar lines. When a test runner prints lines for a test that it then marks as failed, or marks as failed and then explains, those lines stay in the shortened view word for word, for as many as the bound allows: a test with many lines shows its first and last ones, and an output with many failures shows full messages for the first ones and still names every failed test that was named before. The bound keeps a very chatty failing test and an output with thousands of failures close to today's size. Lines count as belonging to a failed test because of the runner's own markers, not because they are rare. Check: real or faithfully copied output of `go test -v` (serial, parallel, nested), `cargo test -- --nocapture`, `node --test` and `pytest -v -s`, with near-identical and with distinct test names, one failure at the start, middle and end, many failures, and a failing test with 10,000 lines; savings on output without failures, including logs with scattered unique lines, change by less than one percentage point.
- AC-034: `hypercomp uninstall` says exactly what it does. The question and the help name the four clients, OpenCode included. Stored outputs and statistics stay, and the closing message names their folder; `--purge` deletes them too, only after the rest succeeded, and the question says so. `--purge` deletes only what Hypercompact stores, never follows a link, and is refused for a single client or a project scope. Without a terminal and without `--yes`, nothing changes and the exit code is not 0. A client whose setup cannot be removed is named, the others are still removed, the program stays, and the exit code is 1. Check: tests with isolated home, state and program folders for each case.

## Test Exemptions

Some tests skip themselves when the host cannot run them. Each skip is a platform or environment guard, not a hidden failure, and the test still runs on a host that meets the guard:

- `TestWindowsHookPathWithSpaces` (`internal/adapters/installer/install_test.go`) runs only on Windows, because it checks the Windows hook command form.
- The POSIX fixture tests in `internal/adapters/storage/fs/store_test.go` and `internal/adapters/cli/hookscli/hooks_test.go` skip on hosts without POSIX permission bits or shells, and the permission test skips under root, where `chmod 000` does not block reads.
- `internal/adapters/installer/opencode_plugin_test.go` and `opencode_plugin_mcp_test.go` skip when `node` is missing or on Windows.
- `TestUninstallProgramFailureKeepsData` (`internal/adapters/cli/maincli/uninstall_test.go`) skips on Windows, where a running program is moved aside instead of failing to be deleted. `TestUninstallPurgeDeletesOnlyStoredDataAndFollowsNoLink` and `TestUninstallPurgeLeavesLinkedFolderAlone` skip where the host does not allow creating links.
