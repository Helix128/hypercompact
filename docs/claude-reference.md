# hc-claude reference

Each session binds a writer, mode, model and workspace. Claude Code supplies Bash hook events. An API application executes its own tools and supplies Messages JSON. The local filter accepts bytes from stdin. [Usage guide](claude-usage.md)

## Commands and environment

| Command | Contract |
| --- | --- |
| `help`, `--help` | Print supported commands. Invoking the program without arguments also prints help. |
| `doctor` | Report Claude Code availability, version, key presence and state directory in JSON. |
| `profile MODEL` | Report documented cache minimum, thinking behavior, prices and source links. |
| `init --model MODEL [--writer api\|filter] [--mode observe\|compact]` | Print a new session ID. Defaults to `api` and `observe`. |
| `run --model MODEL [--mode observe\|compact] -- [args]` | Bind a fresh native Claude Code session and register hooks. `hypercomp claude` supplies the model and defaults to active compaction. |
| `resume -- [args]` | Resume the bound native Claude Code session from its original directory. |
| `hook` | Read one native hook event from stdin and emit a replacement or neutral response. |
| `filter` | Return a reversible view or the input bytes from a filter session. |
| `show ID [--lines FIRST:LAST]` | Recover the original or an inclusive, one-based line range. Use the original ID printed in the view. |
| `request [options]` | Read Messages JSON from stdin and send it to the official Anthropic endpoint. Write the provider response body or SSE to stdout. |
| `report` | Interpret JSON or SSE usage from stdin without contacting the provider. |
| `stats` | Show the active session counters in JSON. |

Export `HC_CLAUDE_SESSION` to open an existing session. The launcher provides it to the hooks and Bash. `HC_CLAUDE_STATE_DIR` overrides the local state directory and requires an absolute path. Otherwise the directory follows `XDG_STATE_HOME` or `HOME`. Only the API command needs `ANTHROPIC_API_KEY`. `PATH` must contain Claude Code. The native launcher adds its binary directory to the child’s PATH for recovery. The Hypercompact session ID, native UUID, tool call ID and original output ID belong to different namespaces. [CLI implementation](../internal/claudecli/cli.go) · [State guide](claude-usage.md#local-state)

## Session and request handling

1. **Eligibility.** Messages API uses the most recent complete group of adjacent assistant calls and user tool results. The adapter needs a successful string output from a recognized direct Bash call and checks the call ID and hash against the earlier response from the exact resolved model. Programmatic calls, multimodal output, errors and unknown shapes pass through. [Tool result indexing](../internal/messages/messages.go) · [Response attribution](../internal/messages/response.go)
2. **Commit.** Before exposing a view, atomically save the decision, the hash and, when transformed, both original and view. Parallel results commit together. When saving the new originals would exceed the quota, the store tries to pin the new inputs as literal. If it cannot write those decisions, API mode fails before forwarding. [Session store](../internal/session/store.go)
3. **Replay.** Patch only the selected JSON string spans. Preserve surrounding bytes and compare the projected message prefix and stable `model`, `system`, `tools` and `thinking` settings against the stored hashes. An older recognized retry does not move the frontier backward. [History implementation](../internal/session/history.go) · [Request preparation](../internal/claudecli/request.go)
4. **Native compaction.** The adapter records the signed leading summary from a complete on-demand response for the expected model. If the application retained recent turns, the next window must replay them in order after the signed block. For threshold and clearing policies, the application follows the provider’s native history contract. [Boundary validation](../internal/messages/history.go)
5. **Recovery.** The original is scoped to the canonical workspace and the session. `show` verifies its integrity. Any truncation that happened before Hypercompact received the output remains part of the input. [Cargo rules](../internal/session/cargo.go) · [Claude Code hook](../internal/claudecli/hook.go)

The Bash hook changes only `stdout` in the recognized `updatedToolOutput` shape. It leaves stderr, permissions and process control to Claude Code. It counts `PreCompact` and `PostCompact` events. A missing session or unfamiliar shape returns the neutral object `{}`. Two closed Cargo parsers require valid UTF-8 and a minimum net reduction of 20% and 512 bytes including the recovery marker. The candidate range is 4 KiB to 1 MiB. [Hook implementation](../internal/claudecli/hook.go) · [Storage implementation](../internal/session/store.go)

## Troubleshooting

| Symptom | Check |
| --- | --- |
| Output stays literal | Check `stats`, compact mode, the workspace, the tool name and direct Cargo command, and the output shape. Logs outside the recognized formats stay literal. |
| `session already in use` | Wait for the current command to finish. In streaming mode, wait for the `request` process to exit before sending the next turn. |
| `session unavailable or expired` or `reference unavailable` | Check the state directory, session, workspace and original ID. Start a clean session if transformed state expired. |
| `session replay differs; start a new session` | Compare the outgoing history and tool result with the recorded turn. Start a separate session for a deliberate branch. |
| `input exceeds inspection limit` | JSON inspection is capped at 8 MiB. A filter input over 1 MiB is forwarded literally. An oversized API response can be delivered before the adapter reports that it could not attribute calls. |
| HTTP error or interrupted stream | Check stdout, stderr and the process exit status. The provider may already have processed the attempt. The adapter does not attribute tool calls from a partial stream. |

## Metrics and test coverage

`report` describes a single response. `usage_source`, `partial` and `cost_status` indicate which accounting path was available. `estimated_cost_usd` reflects the standard documented token tariff and appears only when the necessary facts are available. `stats` accumulates session events and attempts. Read token and cost totals with the counters for attempts missing complete totals or prices. Hook bytes describe payload size. [Usage accounting](../internal/claudeusage/report.go) · [Model profiles](../internal/claudeusage/profile.go) · [Session counters](../internal/session/stats.go)

- Messages fixtures check parallel results, signed blocks, cache markers, invalid JSON and opaque fields. [Messages tests](../internal/messages/messages_test.go) · [Cache tests](../internal/messages/cache_test.go)
- HTTP fixtures check replay after reopening, native boundaries, interrupted SSE and upstream errors. [Request tests](../internal/claudecli/request_test.go)
- Storage fixtures check workspace isolation, locking, expiration, original integrity and Cargo parsing. [Storage tests](../internal/session/store_test.go) · [Cargo tests](../internal/session/cargo_test.go)
- Usage fixtures check iteration accounting, absent values, cache TTLs and Haiku’s long-input rate. [Usage tests](../internal/claudeusage/report_test.go)
