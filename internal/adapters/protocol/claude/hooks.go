package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"

	"hypercompact/internal/adapters/hookenv"
	"hypercompact/internal/adapters/protocol/strictjson"
	fs "hypercompact/internal/adapters/storage/fs"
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
		Agent   string `json:"agent_id"` // set only inside a subagent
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

	open := hookenv.OpenSession(root, ".", sid, "claude|"+mode, true)
	// A Bash call that ran, however it ended, proves its agent can run the recovery command.
	if event.Name == "Bash" && (event.Event == "PostToolUse" || event.Event == "PostToolUseFailure") {
		var done func()
		open, done = noteShell(open, root, sid, event.Agent)
		defer done()
	}

	switch event.Event {
	case "PostCompact", "PostToolUseFailure":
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
			return handleClaudeBash(open, mode, router, semantic, event.ID, event.Input.Background, event.Input.Command, event.Response, out)
		}
		return handleClaudeOtherTool(requireShell(open, event.Agent), mode, router, semantic, event.Name, event.ID, event.Response, out)
	default:
		return neutral()
	}
}

// noteShell records agent on the first session opened through the returned
// function. done covers events that open none: it reads first, so a known agent
// costs no write.
func noteShell(open app.Open, root, sid, agent string) (app.Open, func()) {
	opened := false
	noting := func() (app.Handle, error) {
		h, err := open()
		if err == nil {
			opened = true
			if log, ok := h.(app.ShellLog); ok {
				_ = log.RecordShell(agent) // on failure results stay whole
			}
		}
		return h, err
	}
	return noting, func() {
		if opened {
			return
		}
		if s, err := fs.OpenReadOnly(root, ".", sid); err == nil && s.HasShell(agent) {
			return
		}
		if h, err := noting(); err == nil {
			_ = h.Close()
		}
	}
}

// requireShell refuses the session, leaving the result whole, unless agent has
// run Bash: the recovery command needs a shell.
func requireShell(open app.Open, agent string) app.Open {
	return func() (app.Handle, error) {
		h, err := open()
		if err != nil {
			return nil, err
		}
		if log, ok := h.(app.ShellLog); !ok || !log.HasShell(agent) {
			_ = h.Close()
			return nil, errors.New("agent has no shell")
		}
		return h, nil
	}
}

// exitCodeText finds the exit status Claude Code reports for a failed Bash call.
var exitCodeText = regexp.MustCompile(`(?i)\bexit code:?\s*(-?\d+)`)

const preCompactGuidance = "Follow the user's instructions for this compaction, including any manual focus. Where consistent with that focus, preserve the user goal, decisions, constraints, open Hypercoop task IDs, relevant files, next steps, and tests run with their outcomes. Keep the summary concise and omit secrets and raw logs."

func handleClaudeBash(open app.Open, mode string, router bool, semantic app.SemanticProjection, callID string, background bool, command string, rawResp json.RawMessage, out io.Writer) error {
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

func handleClaudeOtherTool(open app.Open, mode string, router bool, semantic app.SemanticProjection, toolName, callID string, rawResp json.RawMessage, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{}\n"); return e }
	var kind string
	switch {
	case toolName == "Grep" || toolName == "Glob":
		kind = "search"
	case strings.HasPrefix(toolName, "mcp__"):
		kind = "mcp"
	default:
		return neutral()
	}

	text, shape, ok := extractTextField(rawResp)
	if !ok || text == "" {
		return neutral()
	}
	result, err := app.ProjectWithSemantic(open, mode, callID, kind, text, false, router, semantic)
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
