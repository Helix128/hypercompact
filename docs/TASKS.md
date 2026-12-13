---
schema_version: 1
kind: spec
id: tasks
required_sections:
  - Tasks
---
## Tasks

- [x] T001: Audit compaction codecs: find ratio and fidelity gaps, rank opportunities with measurements | depends: - | accepts: AC-002 | class: research
- [x] T002: Audit security and robustness of hooks, proxy, installer, updater and store; list concrete defects | depends: - | accepts: AC-005, AC-006, AC-007 | class: research
- [x] T003: Audit docs, CLI help consistency and CI gaps against real code | depends: - | accepts: AC-008, AC-009, AC-010 | class: research
- [x] T004: Tests for cliargs, evidencecli and proxycli | depends: - | accepts: AC-003, AC-009 | files: internal/adapters/cli/cliargs, internal/adapters/cli/evidencecli, internal/adapters/cli/proxycli | class: impl
- [x] T005: Tests for protocol/agy, protocol/codex and protocol/strictjson plus strict JSON fuzz | depends: - | accepts: AC-003, AC-004, AC-007 | files: internal/adapters/protocol/agy, internal/adapters/protocol/codex, internal/adapters/protocol/strictjson | class: impl
- [x] T006: Tests for hookenv, runner and application/update | depends: - | accepts: AC-003, AC-006 | files: internal/adapters/hookenv, internal/adapters/runner, internal/application/update | class: impl
- [x] T007: Fold round-trip fuzz and property tests | depends: - | accepts: AC-004 | files: internal/domain/compact/fuzz_test.go | class: impl
- [x] T008: Implement top compaction improvements from T001 (codec v2 allowed, v1 originals stay readable) and record results | depends: T001, T007 | accepts: AC-001, AC-002 | files: internal/domain/compact, docs/benchmarks/results.md | class: impl
- [x] T009: Fix store concurrency and race defects from T002, add concurrent-writer test | depends: T002 | accepts: AC-005 | files: internal/adapters/storage/fs | class: impl
- [x] T010: Harden installer and release adapter per T002 (traversal, checksum, partial install) | depends: T002, T006 | accepts: AC-006 | files: internal/adapters/installer, internal/adapters/release | class: impl
- [x] T011: Harden hooks and proxy against malformed input per T002 | depends: T002, T005 | accepts: AC-007 | files: internal/application/hooks, internal/application/proxy, internal/adapters/httpproxy, internal/adapters/protocol/claude, internal/adapters/protocol/responses | class: impl
- [x] T012: Fix docs, README, ARCHITECTURE.md, .gitignore per T003 | depends: T003 | accepts: AC-008 | files: README.md, ARCHITECTURE.md, CONTRIBUTING.md, .gitignore, docs/README.md | class: impl
- [x] T013: Normalize CLI help and errors per T003 with tests | depends: T003, T004 | accepts: AC-009 | files: internal/adapters/cli/maincli, internal/adapters/cli/hookscli | class: impl
- [x] T014: CI workflow with build, vet, test, race, python tests per T003 | depends: T003 | accepts: AC-010 | files: .github/workflows | class: impl
- [x] T015: Runner forwards signals, returns 128+sig and 127 exit codes, forwards stdin, per T002 | depends: T002, T006 | accepts: AC-007 | files: internal/adapters/runner, cmd/hypercomp | class: impl
- [x] T016: Fix remaining stale docs per T003 section 2 (SECURITY, benchmarks, reference, architecture, guides, docs/ARCHITECTURE.md, legacy names in policy/command.go) | depends: T003, T012 | accepts: AC-008 | files: SECURITY.md, docs/benchmarks, docs/reference, docs/architecture, docs/guides, docs/ARCHITECTURE.md, internal/domain/policy/command.go | class: impl
- [x] T017: Follow-up fixes - require https for update/release URLs (loopback http allowed), proxycli report rejects malformed stdin, guard splitPipeRow against a lone pipe character, chunked over-cap and observeSeen reset tests, fix SIGTERM test start race, gofmt three files and make the CI gofmt step blocking | depends: T008, T010, T011, T015 | accepts: AC-004, AC-006, AC-007, AC-010 | files: internal/adapters/cli/hookscli/update.go, internal/adapters/cli/proxycli, internal/adapters/httpproxy, internal/application/proxy, internal/adapters/runner, internal/domain/compact, internal/domain/trajectory, .github/workflows | class: impl
- [x] T018: Research and prototype alternative folds for ls -la, ps aux and kubectl get pods that keep identifiers and anomalies while compressing well, measured offline on a scratch copy | depends: T008 | accepts: AC-002 | class: research
- [x] T019: Implement the best fold strategy from T018 for ls, ps and kubectl with tests and a results.md update | depends: T018, T017 | accepts: AC-002, AC-004 | files: internal/domain/compact, docs/benchmarks | class: impl
- [x] T020: Fix fold defects - web fold must never emit a view without a recover pointer, fold gcc tsc and panic dumps, protect Z D T and CrashLoopBackOff rows in the generic fold, fix ps small-label ambiguity, list date-named files in ls, flag private-permission dirs | depends: T019 | accepts: AC-002, AC-004 | files: internal/domain/compact, docs/benchmarks | class: impl
- [x] T021: Fix store defects - garbage-collect corrupt sessions, avoid rewriting whole state.json on read paths, clean stale session temp files, reject trailing data in state.json, bound the git call in workspaceKey with a timeout | depends: T019 | accepts: AC-005 | files: internal/adapters/storage/fs | class: impl
- [x] T022: Harden updater - strict tar entry name check, install target resolution via symlinks, redirect policy limited to https and same release hosts, fetch checksums and archive from one pinned release tag, document the integrity-not-authenticity limit | depends: T017 | accepts: AC-006 | files: internal/application/update, internal/adapters/release, internal/adapters/installer, internal/adapters/cli/hookscli/update.go | class: impl
- [x] T023: Runner uses the user shell and streams stdout, MCP stdio oversized line returns a JSON-RPC error instead of exiting | depends: T017 | accepts: AC-007 | files: internal/adapters/runner, internal/adapters/protocol/mcp | class: impl
- [x] T024: Fix misleading router-matrix success_rate and document that router and cost policy apply only under router mode | depends: T019 | accepts: AC-008 | files: internal/domain/trajectory, docs/reference | class: impl
- [x] T025: Sign checksums.txt with ed25519 in the release workflow and verify the signature in the updater before trusting any hash | depends: T022 | accepts: AC-006, AC-010 | files: internal/application/update, internal/adapters/cli/hookscli/update.go, internal/adapters/release, .github/workflows/release.yml, scripts/install-release.sh, tests/test_install_release.py, SECURITY.md, cmd/hypercomp-sign | class: impl
- [x] T026: Define semantic fallback port and implement bounded Haiku HTTP adapter with mock tests | depends: - | accepts: AC-011 | files: internal/domain/compact/semantic.go, internal/adapters/anthropic | class: impl
- [x] T027: After review, verify semantic candidates, record outcome counters and persist recoverable views for byte-exact replay | depends: T026 | accepts: AC-012 | files: internal/domain/compact/invariants.go, internal/domain/compact/semantic_test.go, internal/domain/session, internal/adapters/storage/fs | class: impl
- [x] T028: Wire opt-in to hooks and exec and expose outcome counters in CLI stats | depends: T027 | accepts: AC-013 | files: internal/application/hooks, internal/adapters/protocol/claude, internal/adapters/cli/hookscli, internal/adapters/runner, internal/domain/session | class: impl
- [x] T029: Port the CLI, store and release flow to native Windows x64 and ARM64 and test both OS families | depends: T028 | accepts: AC-014, AC-015 | files: cmd, internal, .github/workflows, README.md, scripts/install-release.ps1, scripts/install-release.sh, go.mod, go.sum | class: impl

- [x] T030: Align HyperAI documentation and compare alternatives | depends: - | accepts: AC-016 | files: README.md, docs/README.md, docs/guides/setup.md, docs/guides/claude.md, docs/guides/codex.md, docs/alternatives.md, docs/reference/hooks-cli.md
