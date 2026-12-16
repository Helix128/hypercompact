// Package opencode handles the events that the Hypercompact OpenCode plugin
// forwards from OpenCode's tool and session hooks.
package opencode

import (
	"bytes"
	"encoding/json"
	"io"

	"hypercompact/internal/adapters/hookenv"
	"hypercompact/internal/adapters/protocol/strictjson"
	app "hypercompact/internal/application/hooks"
	"hypercompact/internal/domain/compact"
	"hypercompact/internal/domain/policy"
	"hypercompact/internal/domain/session"
)

// SessionContext is added to the system instructions of every agent request.
const SessionContext = "Hypercompact active: folded tool outputs include `hypercomp show <id>` (or `--lines FIRST:LAST`) to recover exact originals. " + hookenv.RecoveryRubric + " " +
	"When shell is unavailable, recover folded results with the `artifact_evidence` tool of the `hypercompact-skills` MCP server. " +
	"Always use the `hypercompact-skills` MCP server to discover and read skills, including skills explicitly named by the user. Call `skill_search` first, then `skill_open` for the relevant sections. Use this workflow for skill requests instead of the native skill list, the skill tool, or direct SKILL.md reads."

// CompactionGuidance is added to the system instructions of compaction requests.
const CompactionGuidance = "Follow the user's instructions for this compaction, including any manual focus. Where consistent with that focus, preserve the user goal, decisions, constraints, open Hypercoop task IDs, relevant files, next steps, and tests run with their outcomes. Keep the summary concise and omit secrets and raw logs."

type event struct {
	Event    string          `json:"hook_event_name"`
	Session  string          `json:"session_id"`
	Cwd      string          `json:"cwd"`
	Tool     string          `json:"tool_name"`
	ID       string          `json:"tool_use_id"`
	MCP      bool            `json:"mcp"`
	Input    json.RawMessage `json:"tool_input"`
	Response json.RawMessage `json:"tool_response"`
}

type textPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Handle consumes one plugin event and writes the plugin response.
func Handle(selfBin, mode string, in io.Reader, out io.Writer) error {
	return HandleWithSemantic(selfBin, mode, false, nil, in, out)
}

func HandleWithSemantic(selfBin, mode string, router bool, semantic app.SemanticProjection, in io.Reader, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{}\n"); return e }
	body, err := hookenv.ReadBounded(in)
	if err != nil || strictjson.ValidateJSON(body) != nil {
		return neutral()
	}
	var ev event
	if json.Unmarshal(body, &ev) != nil || ev.Session == "" || !hookenv.SameCwd(ev.Cwd) {
		return neutral()
	}
	root, err := hookenv.StateRootForAgent("opencode")
	if err != nil {
		return neutral()
	}
	sid := session.SessionIDForKey("opencode", ev.Cwd, ev.Session)
	switch ev.Event {
	case "SessionStart":
		return json.NewEncoder(out).Encode(map[string]string{"system": SessionContext})
	case "PreCompact":
		open := hookenv.OpenSession(root, ".", sid, "opencode|"+mode, true)
		app.Event(open, "PreCompact")
		text := CompactionGuidance
		if s, err := open(); err == nil {
			if evidence := app.CompactionEvidence(s); evidence != "" {
				text += "\nKeep these facts in the summary verbatim.\n" + evidence
			}
			s.Close()
		}
		return json.NewEncoder(out).Encode(map[string]string{"system": text})
	case "PostToolUseFailure":
		app.Event(hookenv.OpenSession(root, ".", sid, "opencode|"+mode, true), "PostToolUseFailure")
		return neutral()
	case "PostToolUse":
		if ev.ID == "" {
			return neutral()
		}
		var content []json.RawMessage
		var ok bool
		if ev.Tool == "shell" {
			content, ok = handleShell(root, sid, mode, router, semantic, ev)
		} else {
			content, ok = handleOther(root, sid, mode, router, semantic, ev)
		}
		if !ok {
			return neutral()
		}
		return json.NewEncoder(out).Encode(map[string]any{"content": content})
	default:
		return neutral()
	}
}

type toolResult struct {
	Output  json.RawMessage `json:"output"`
	Content json.RawMessage `json:"content"`
}

// handleShell folds the first content part, which OpenCode fills with the
// combined command output, and keeps the exit status part that follows it.
func handleShell(root, sid, mode string, router bool, semantic app.SemanticProjection, ev event) ([]json.RawMessage, bool) {
	var input struct {
		Command    string `json:"command"`
		Background bool   `json:"background"`
	}
	if json.Unmarshal(ev.Input, &input) != nil || input.Background || !policy.CanCompactBashCommand(input.Command) {
		return nil, false
	}
	var res toolResult
	if json.Unmarshal(ev.Response, &res) != nil {
		return nil, false
	}
	var output struct {
		ExitCode *int   `json:"exitCode"`
		Output   string `json:"output"`
	}
	if json.Unmarshal(res.Output, &output) != nil || output.ExitCode == nil || output.Output == "" {
		return nil, false
	}
	var parts []json.RawMessage
	if json.Unmarshal(res.Content, &parts) != nil || len(parts) == 0 {
		return nil, false
	}
	var first textPart
	if json.Unmarshal(parts[0], &first) != nil || first.Type != "text" || first.Text != output.Output {
		return nil, false
	}
	exit := *output.ExitCode
	open := hookenv.OpenSession(root, ".", sid, "opencode|"+mode, true)
	app.RecordFailure(open, exit)
	kind := ""
	if exit != 0 {
		kind = "failing-test"
	} else if !router && policy.PersistentEffect(input.Command) && compact.PersistentApplies(output.Output) {
		kind = compact.PersistentKind
	}
	result, err := app.ProjectWithSemantic(open, mode, ev.ID, kind, output.Output, false, router, semantic)
	if err != nil || result == output.Output {
		return nil, false
	}
	replaced, err := json.Marshal(textPart{Type: "text", Text: result})
	if err != nil {
		return nil, false
	}
	parts[0] = replaced
	return parts, true
}

func handleOther(root, sid, mode string, router bool, semantic app.SemanticProjection, ev event) ([]json.RawMessage, bool) {
	var kind string
	switch {
	case ev.Tool == "grep" || ev.Tool == "glob":
		kind = "search"
	case ev.Tool == "webfetch" || ev.Tool == "websearch":
		kind = "web"
	case ev.MCP:
		kind = "mcp"
	default:
		return nil, false
	}
	var res toolResult
	if json.Unmarshal(ev.Response, &res) != nil {
		return nil, false
	}
	text, ok := singleText(res.Content)
	if !ok || text == "" {
		return nil, false
	}
	result, err := app.ProjectWithSemantic(hookenv.OpenSession(root, ".", sid, "opencode|"+mode, true), mode, ev.ID, kind, text, false, router, semantic)
	if err != nil || result == text {
		return nil, false
	}
	replaced, err := json.Marshal(textPart{Type: "text", Text: result})
	if err != nil {
		return nil, false
	}
	return []json.RawMessage{replaced}, true
}

// singleText accepts a plain string or exactly one text part.
func singleText(raw json.RawMessage) (string, bool) {
	var str string
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte{'"'}) && json.Unmarshal(raw, &str) == nil {
		return str, true
	}
	var parts []textPart
	if json.Unmarshal(raw, &parts) == nil && len(parts) == 1 && parts[0].Type == "text" {
		return parts[0].Text, true
	}
	return "", false
}
