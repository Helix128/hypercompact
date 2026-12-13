package claude

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"

	"hypercompact/internal/adapters/hookenv"
	"hypercompact/internal/adapters/protocol/strictjson"
	app "hypercompact/internal/application/hooks"
	"hypercompact/internal/domain/compact"
	"hypercompact/internal/domain/policy"
	"hypercompact/internal/domain/session"
)

// Handle consumes Claude Code lifecycle events and emits official hook responses.
func Handle(selfBin, mode string, in io.Reader, out io.Writer) error {
	return HandleWithRouter(selfBin, mode, false, in, out)
}

func HandleWithRouter(selfBin, mode string, router bool, in io.Reader, out io.Writer) error {
	return HandleWithSemantic(selfBin, mode, router, nil, in, out)
}

func HandleWithSemantic(selfBin, mode string, router bool, semantic app.SemanticProjection, in io.Reader, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{}\n"); return e }
	body, err := hookenv.ReadBounded(in)
	if err != nil || strictjson.ValidateJSON(body) != nil {
		return neutral()
	}
	var event struct {
		Event   string `json:"hook_event_name"`
		Source  string `json:"source"`
		Name    string `json:"tool_name"`
		ID      string `json:"tool_use_id"`
		Session string `json:"session_id"`
		Cwd     string `json:"cwd"`
		Input   struct {
			Command    string `json:"command"`
			Background bool   `json:"run_in_background"`
		} `json:"tool_input"`
		Response json.RawMessage `json:"tool_response"`
		Error    string          `json:"error"`
	}
	if json.Unmarshal(body, &event) != nil || event.Session == "" || !hookenv.SameCwd(event.Cwd) {
		return neutral()
	}
	sid := session.SessionIDForKey("claude", event.Cwd, event.Session)
	if event.Event == "SessionStart" {
		return hookenv.WriteSessionStart(out, "claude", event.Source, sid)
	}
	if event.Event == "PreCompact" {
		if root, err := hookenv.StateRootForAgent("claude"); err == nil {
			app.Event(hookenv.OpenSession(root, ".", sid, "claude|"+mode, true), event.Event)
		}
		_, err := io.WriteString(out, preCompactGuidance+"\n")
		return err
	}
	root, err := hookenv.StateRootForAgent("claude")
	if err != nil {
		return neutral()
	}

	switch event.Event {
	case "PostCompact", "PostToolUseFailure":
		open := hookenv.OpenSession(root, ".", sid, "claude|"+mode, true)
		app.Event(open, event.Event)
		if event.Event == "PostToolUseFailure" && event.Name == "Bash" {
			if m := exitCodeText.FindStringSubmatch(event.Error); m != nil {
				if code, err := strconv.Atoi(m[1]); err == nil {
					app.RecordFailure(open, code)
				}
			}
		}
		return neutral()
	case "PreToolUse":
		if event.Name != "Bash" || event.ID == "" || event.Input.Background {
			return neutral()
		}
		wrapped, ok := app.PlanCommand(event.Input.Command, selfBin, "claude", sid, event.ID, mode)
		if !ok {
			return neutral()
		}
		return json.NewEncoder(out).Encode(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName": "PreToolUse",
				"updatedInput": map[string]any{
					"command": wrapped,
				},
			},
		})
	case "PostToolUse":
		if event.ID == "" {
			return neutral()
		}
		if event.Name == "Bash" {
			return handleClaudeBash(root, sid, mode, router, semantic, event.ID, event.Input.Background, event.Input.Command, event.Response, out)
		}
		return handleClaudeOtherTool(root, sid, mode, router, semantic, event.Name, event.ID, event.Response, out)
	default:
		return neutral()
	}
}

// exitCodeText finds the exit status Claude Code reports for a failed Bash call.
var exitCodeText = regexp.MustCompile(`(?i)\bexit code:?\s*(-?\d+)`)

const preCompactGuidance = "Follow the user's instructions for this compaction, including any manual focus. Where consistent with that focus, preserve the user goal, decisions, constraints, open Hypercoop task IDs, relevant files, next steps, and tests run with their outcomes. Keep the summary concise and omit secrets and raw logs."

func handleClaudeBash(root, sid, mode string, router bool, semantic app.SemanticProjection, callID string, background bool, command string, rawResp json.RawMessage, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{}\n"); return e }
	if background || !policy.CanCompactBashCommand(command) {
		return neutral()
	}
	var r map[string]json.RawMessage
	if json.Unmarshal(rawResp, &r) != nil {
		return neutral()
	}
	kind := ""
	exit, exitKnown := 0, false
	for k := range r {
		switch k {
		case "stdout", "stderr", "interrupted", "isImage":
		case "exitCode":
			code, err := strconv.Atoi(string(r[k]))
			if err != nil {
				return neutral()
			}
			exit, exitKnown = code, true
			if code != 0 {
				kind = "failing-test"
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
	open := hookenv.OpenSession(root, ".", sid, "claude|"+mode, true)
	app.RecordFailure(open, exit)
	if mode == "compact" && exit == 0 && stderr != "" {
		if _, passing := compact.PassingSummary(stdout); passing {
			return neutral()
		}
	}
	// The persistent view claims success, so it needs a known zero exit code.
	if exitKnown && exit == 0 && !router && policy.PersistentEffect(command) && compact.PersistentApplies(stdout) {
		kind = compact.PersistentKind
	}
	result, err := app.ProjectWithSemantic(open, mode, callID, kind, stdout, false, router, semantic)
	if err != nil {
		return neutral()
	}
	if result == stdout {
		return neutral()
	}
	if exitKnown && exit != 0 {
		result = compact.ExitNote(exit) + result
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

func handleClaudeOtherTool(root, sid, mode string, router bool, semantic app.SemanticProjection, toolName, callID string, rawResp json.RawMessage, out io.Writer) error {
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
	result, err := app.ProjectWithSemantic(hookenv.OpenSession(root, ".", sid, "claude|"+mode, true), mode, callID, kind, text, false, router, semantic)
	if err != nil {
		return neutral()
	}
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
