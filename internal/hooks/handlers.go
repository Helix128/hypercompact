package hooks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"hypercompact/internal/responses"
	"hypercompact/internal/session"
)

func readBounded(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, responses.MaxBytes+1))
	if len(b) > responses.MaxBytes {
		return nil, io.ErrShortBuffer
	}
	return b, err
}

func sameCwd(hookCwd string) bool {
	if hookCwd == "" {
		return false
	}
	work, err := os.Getwd()
	if err != nil {
		return false
	}
	a, err := filepath.EvalSymlinks(hookCwd)
	if err != nil {
		return false
	}
	b, err := filepath.EvalSymlinks(work)
	return err == nil && a == b
}

func canonAbsDir(dir string) (string, bool) {
	if !filepath.IsAbs(dir) {
		return "", false
	}
	c, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return filepath.Clean(dir), true
	}
	return c, true
}

const sessionRecoveryHint = "Hypercompact active: folded tool outputs include `hc-hooks show <id>` (or `--lines FIRST:LAST`) to recover exact originals."

// HandleClaude consumes Claude Code lifecycle events and emits official hook responses.
func HandleClaude(mode string, in io.Reader, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{}\n"); return e }
	body, err := readBounded(in)
	if err != nil || responses.ValidateJSON(body) != nil {
		return neutral()
	}
	var event struct {
		Event   string `json:"hook_event_name"`
		Name    string `json:"tool_name"`
		ID      string `json:"tool_use_id"`
		Session string `json:"session_id"`
		Cwd     string `json:"cwd"`
		Input   struct {
			Command    string `json:"command"`
			Background bool   `json:"run_in_background"`
		} `json:"tool_input"`
		Response json.RawMessage `json:"tool_response"`
	}
	if json.Unmarshal(body, &event) != nil || event.Session == "" || !sameCwd(event.Cwd) {
		return neutral()
	}
	root, err := stateRootForAgent("claude")
	if err != nil {
		return neutral()
	}
	sid := session.SessionIDForKey("claude", event.Cwd, event.Session)

	switch event.Event {
	case "SessionStart":
		return json.NewEncoder(out).Encode(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "SessionStart",
				"additionalContext": sessionRecoveryHint,
			},
		})
	case "PreCompact":
		if s, err := session.OpenOrCreate(root, ".", sid, "claude|"+mode, "hc-hooks show"); err == nil {
			_ = s.UpdateStats(func(v *session.Stats) { v.PreCompact++ })
			_ = s.Close()
		}
		return neutral()
	case "PostCompact":
		var refs []string
		if s, err := session.OpenOrCreate(root, ".", sid, "claude|"+mode, "hc-hooks show"); err == nil {
			_ = s.UpdateStats(func(v *session.Stats) { v.PostCompact++ })
			refs, _ = s.RecentRefs(8)
			_ = s.Close()
		}
		if len(refs) == 0 {
			return neutral()
		}
		return json.NewEncoder(out).Encode(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "PostCompact",
				"additionalContext": "Hypercompact originals still recoverable via `hc-hooks show <id>`: " + strings.Join(refs, ", "),
			},
		})
	case "PostToolUseFailure":
		if s, err := session.OpenOrCreate(root, ".", sid, "claude|"+mode, "hc-hooks show"); err == nil {
			_ = s.UpdateStats(func(v *session.Stats) { v.ToolFailures++ })
			_ = s.Close()
		}
		return neutral()
	case "PostToolUse":
		if event.ID == "" {
			return neutral()
		}
		if event.Name == "Bash" {
			return handleClaudeBash(root, sid, mode, event.ID, event.Input.Background, event.Input.Command, event.Response, out)
		}
		return handleClaudeOtherTool(root, sid, mode, event.Name, event.ID, event.Response, out)
	default:
		return neutral()
	}
}

func handleClaudeBash(root, sid, mode, callID string, background bool, command string, rawResp json.RawMessage, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{}\n"); return e }
	if background || !CanCompactBashCommand(command) {
		return neutral()
	}
	var r map[string]json.RawMessage
	if json.Unmarshal(rawResp, &r) != nil {
		return neutral()
	}
	for k := range r {
		switch k {
		case "stdout", "stderr", "interrupted", "isImage":
		case "exitCode":
			if string(r[k]) != "0" {
				return neutral()
			}
		case "noOutputExpected":
			if string(r[k]) != "false" {
				return neutral()
			}
		default:
			return neutral()
		}
	}
	var stdout, stderr string
	if !bytes.HasPrefix(r["stdout"], []byte{'"'}) || json.Unmarshal(r["stdout"], &stdout) != nil ||
		!bytes.HasPrefix(r["stderr"], []byte{'"'}) || json.Unmarshal(r["stderr"], &stderr) != nil ||
		string(r["interrupted"]) != "false" || (r["isImage"] != nil && string(r["isImage"]) != "false") {
		return neutral()
	}
	s, err := session.OpenOrCreate(root, ".", sid, "claude|"+mode, "hc-hooks show")
	if err != nil {
		return neutral()
	}
	defer s.Close()

	result := stdout
	if mode == "compact" {
		result, err = s.ProjectAuto(callID, stdout)
		if err != nil {
			return neutral()
		}
	}
	_ = s.UpdateStats(func(v *session.Stats) {
		v.HookEligible++
		v.BeforeBytes += int64(len(stdout))
		v.AfterBytes += int64(len(result))
		if stdout != result {
			v.HookChanged++
		}
	})
	if result == stdout {
		return neutral()
	}
	r["stdout"], err = json.Marshal(result)
	if err != nil {
		return neutral()
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "PostToolUse",
			"updatedToolOutput": r,
		},
	})
}

func extractTextField(raw json.RawMessage) (string, string, bool) {
	var str string
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte{'"'}) && json.Unmarshal(raw, &str) == nil {
		return str, "", true
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		for _, k := range []string{"stdout", "content", "result", "text"} {
			if v, ok := obj[k]; ok && bytes.HasPrefix(bytes.TrimSpace(v), []byte{'"'}) && json.Unmarshal(v, &str) == nil {
				return str, k, true
			}
		}
		if v, ok := obj["filenames"]; ok {
			var files []string
			if json.Unmarshal(v, &files) == nil && len(files) > 0 {
				return strings.Join(files, "\n") + "\n", "filenames", true
			}
		}
		if v, ok := obj["content"]; ok {
			var blocks []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if json.Unmarshal(v, &blocks) == nil && len(blocks) == 1 && blocks[0].Type == "text" {
				return blocks[0].Text, "mcp_content", true
			}
		}
	}
	var arr []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &arr) == nil && len(arr) == 1 && arr[0].Type == "text" {
		return arr[0].Text, "mcp_array", true
	}
	return "", "", false
}

func handleClaudeOtherTool(root, sid, mode, toolName, callID string, rawResp json.RawMessage, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{}\n"); return e }
	var kind string
	switch {
	case toolName == "Grep" || toolName == "Glob":
		kind = "search"
	case toolName == "WebFetch" || toolName == "WebSearch":
		kind = "web"
	case strings.HasPrefix(toolName, "mcp__"):
		kind = "mcp"
	default:
		return neutral()
	}

	text, shape, ok := extractTextField(rawResp)
	if !ok || text == "" {
		return neutral()
	}
	s, err := session.OpenOrCreate(root, ".", sid, "claude|"+mode, "hc-hooks show")
	if err != nil {
		return neutral()
	}
	defer s.Close()

	result := text
	if mode == "compact" {
		result, err = s.ProjectKind(callID, kind, text)
		if err != nil {
			return neutral()
		}
	}
	_ = s.UpdateStats(func(v *session.Stats) {
		v.HookEligible++
		v.BeforeBytes += int64(len(text))
		v.AfterBytes += int64(len(result))
		if text != result {
			v.HookChanged++
		}
	})
	if result == text {
		return neutral()
	}

	var updated any
	switch shape {
	case "":
		updated = result
	case "mcp_array":
		updated = []map[string]string{{"type": "text", "text": result}}
	case "mcp_content":
		var obj map[string]any
		if json.Unmarshal(rawResp, &obj) != nil {
			return neutral()
		}
		obj["content"] = []map[string]string{{"type": "text", "text": result}}
		updated = obj
	case "filenames":
		var obj map[string]any
		if json.Unmarshal(rawResp, &obj) != nil {
			return neutral()
		}
		delete(obj, "filenames")
		obj["content"] = result
		updated = obj
	default:
		var obj map[string]any
		if json.Unmarshal(rawResp, &obj) != nil {
			return neutral()
		}
		obj[shape] = result
		updated = obj
	}

	return json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "PostToolUse",
			"updatedToolOutput": updated,
		},
	})
}

// HandleCodex consumes Codex CLI lifecycle JSON and emits official hook responses.
func HandleCodex(selfBin, mode string, in io.Reader, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{}\n"); return e }
	body, err := readBounded(in)
	if err != nil || responses.ValidateJSON(body) != nil {
		return neutral()
	}
	var event struct {
		Event   string `json:"hook_event_name"`
		Name    string `json:"tool_name"`
		ID      string `json:"tool_use_id"`
		Session string `json:"session_id"`
		Cwd     string `json:"cwd"`
		Input   struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}
	if json.Unmarshal(body, &event) != nil || event.Session == "" || !sameCwd(event.Cwd) {
		return neutral()
	}
	sid := session.SessionIDForKey("codex", event.Cwd, event.Session)

	switch event.Event {
	case "SessionStart":
		return json.NewEncoder(out).Encode(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "SessionStart",
				"additionalContext": sessionRecoveryHint,
			},
		})
	case "SubagentStart":
		return json.NewEncoder(out).Encode(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "SubagentStart",
				"additionalContext": "Hypercompact active: keep subagent results concise with exact paths and line numbers; use `hc-hooks show <id> --lines A:B` if a tool output is folded.",
			},
		})
	case "PreCompact", "PostCompact":
		if root, err := stateRootForAgent("codex"); err == nil {
			if s, err := session.OpenOrCreate(root, ".", sid, "codex|"+mode, "hc-hooks show"); err == nil {
				_ = s.UpdateStats(func(v *session.Stats) {
					if event.Event == "PreCompact" {
						v.PreCompact++
					} else {
						v.PostCompact++
					}
				})
				_ = s.Close()
			}
		}
		return neutral()
	case "PreToolUse":
		if event.Name != "Bash" || event.ID == "" {
			return neutral()
		}
		argv, mergeStderr, useShell, ok := ShouldWrapCommand(event.Input.Command)
		if !ok {
			return neutral()
		}
		wrapped := BuildWrappedCommand(selfBin, "codex", sid, event.ID, mode, mergeStderr, useShell, argv)
		return json.NewEncoder(out).Encode(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":      "PreToolUse",
				"permissionDecision": "allow",
				"updatedInput": map[string]any{
					"command": wrapped,
				},
			},
		})
	default:
		return neutral()
	}
}

// HandleAgy consumes Antigravity (agy) camelCase lifecycle JSON and emits official responses.
func HandleAgy(selfBin, mode string, in io.Reader, out io.Writer) error {
	var peek struct {
		Event          string `json:"hookEventName"`
		ConversationID string `json:"conversationId"`
		Cwd            string `json:"cwd"`
		ToolCall       struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Args struct {
				CommandLine   string `json:"CommandLine"`
				IsDaemon      bool   `json:"IsDaemon"`
				BypassSandbox bool   `json:"BypassSandbox"`
			} `json:"args"`
		} `json:"toolCall"`
	}
	body, err := readBounded(in)
	if err != nil || responses.ValidateJSON(body) != nil || json.Unmarshal(body, &peek) != nil {
		_, e := io.WriteString(out, "{}\n")
		return e
	}

	switch peek.Event {
	case "SessionStart":
		return json.NewEncoder(out).Encode(map[string]any{
			"injectSteps": []any{
				map[string]any{
					"systemMessage": map[string]any{
						"systemMessage": sessionRecoveryHint,
						"metadata": map[string]any{
							"user_markdown": fmt.Sprintf("_Hypercompact active (%s mode)_", mode),
						},
					},
				},
			},
		})
	case "PostInvocation":
		canonCwd, ok := canonAbsDir(peek.Cwd)
		if !ok || peek.ConversationID == "" {
			_, e := io.WriteString(out, "{}\n")
			return e
		}
		root, err := stateRootForAgent("agy")
		if err != nil {
			_, e := io.WriteString(out, "{}\n")
			return e
		}
		sid := session.SessionIDForKey("agy", canonCwd, peek.ConversationID)
		s, err := session.Open(root, canonCwd, sid, "agy|"+mode)
		if err != nil {
			_, e := io.WriteString(out, "{}\n")
			return e
		}
		defer s.Close()
		st := s.Stats()
		if st.HookChanged <= st.ReportedChanged || st.BeforeBytes <= 0 {
			_, e := io.WriteString(out, "{}\n")
			return e
		}
		_ = s.UpdateStats(func(v *session.Stats) { v.ReportedChanged = st.HookChanged })
		pct := float64(st.BeforeBytes-st.AfterBytes) * 100.0 / float64(st.BeforeBytes)
		badge := fmt.Sprintf("_Hypercompact compacted %d output(s): %d -> %d bytes (-%.1f%%)_", st.HookChanged, st.BeforeBytes, st.AfterBytes, pct)
		return json.NewEncoder(out).Encode(map[string]any{
			"injectSteps": []any{
				map[string]any{
					"systemMessage": map[string]any{
						"systemMessage": "",
						"metadata": map[string]any{
							"user_markdown": badge,
						},
					},
				},
			},
		})
	case "PreToolUse":
		neutral := func() error { _, e := io.WriteString(out, "{\"decision\":\"ask\"}\n"); return e }
		if peek.ToolCall.Name != "run_command" || peek.ToolCall.ID == "" || peek.ConversationID == "" ||
			peek.ToolCall.Args.IsDaemon || peek.ToolCall.Args.BypassSandbox {
			return neutral()
		}
		canonCwd, ok := canonAbsDir(peek.Cwd)
		if !ok {
			return neutral()
		}
		argv, mergeStderr, useShell, ok := ShouldWrapCommand(strings.TrimSpace(peek.ToolCall.Args.CommandLine))
		if !ok {
			return neutral()
		}
		sid := session.SessionIDForKey("agy", canonCwd, peek.ConversationID)
		wrapped := BuildWrappedCommand(selfBin, "agy", sid, peek.ToolCall.ID, mode, mergeStderr, useShell, argv)
		return json.NewEncoder(out).Encode(map[string]any{
			"decision": "ask",
			"overwrite": map[string]any{
				"CommandLine": wrapped,
			},
		})
	default:
		_, e := io.WriteString(out, "{}\n")
		return e
	}
}
