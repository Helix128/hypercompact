package hooks

import (
	"bytes"
	"encoding/json"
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

// HandleClaude consumes Claude Code PostToolUse / PreCompact / PostCompact JSON
// and emits either {} or updatedToolOutput.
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
		Response map[string]json.RawMessage `json:"tool_response"`
	}
	if json.Unmarshal(body, &event) != nil || event.Session == "" || !sameCwd(event.Cwd) {
		return neutral()
	}
	root, err := stateRootForAgent("claude")
	if err != nil {
		return neutral()
	}
	sid := session.SessionIDForKey("claude", event.Cwd, event.Session)

	if event.Event == "PreCompact" || event.Event == "PostCompact" {
		if s, err := session.OpenOrCreate(root, ".", sid, "claude|"+mode, "hc-hooks show"); err == nil {
			_ = s.UpdateStats(func(v *session.Stats) {
				if event.Event == "PreCompact" {
					v.PreCompact++
				} else {
					v.PostCompact++
				}
			})
			_ = s.Close()
		}
		return neutral()
	}

	if event.Event != "PostToolUse" || event.Name != "Bash" ||
		event.ID == "" || event.Input.Background || !cargoCommand.MatchString(event.Input.Command) {
		return neutral()
	}
	r := event.Response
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
		result, err = s.Project(event.ID, stdout)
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

// HandleCodex consumes Codex CLI PreToolUse / PreCompact / PostCompact JSON
// and emits updatedInput.command wrapping eligible Cargo commands.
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

	if event.Event == "PreCompact" || event.Event == "PostCompact" {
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
	}

	if event.Event != "PreToolUse" || event.Name != "Bash" || event.ID == "" {
		return neutral()
	}
	argv, mergeStderr, ok := ParseEligibleCommand(event.Input.Command)
	if !ok {
		return neutral()
	}
	wrapped := BuildWrappedCommand(selfBin, "codex", sid, event.ID, mode, mergeStderr, argv)
	return json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":      "PreToolUse",
			"permissionDecision": "allow",
			"updatedInput": map[string]any{
				"command": wrapped,
			},
		},
	})
}

// HandleAgy consumes Antigravity (agy) camelCase PreToolUse JSON and emits
// overwrite.CommandLine wrapping eligible Cargo commands.
func HandleAgy(selfBin, mode string, in io.Reader, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{\"decision\":\"ask\"}\n"); return e }
	body, err := readBounded(in)
	if err != nil || responses.ValidateJSON(body) != nil {
		return neutral()
	}
	var event struct {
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
	if json.Unmarshal(body, &event) != nil {
		return neutral()
	}
	if event.Event != "PreToolUse" || event.ToolCall.Name != "run_command" ||
		event.ToolCall.ID == "" || event.ConversationID == "" ||
		event.ToolCall.Args.IsDaemon || event.ToolCall.Args.BypassSandbox {
		return neutral()
	}
	if !filepath.IsAbs(event.Cwd) {
		return neutral()
	}
	canonCwd, err := filepath.EvalSymlinks(event.Cwd)
	if err != nil {
		canonCwd = filepath.Clean(event.Cwd)
	}
	argv, mergeStderr, ok := ParseEligibleCommand(strings.TrimSpace(event.ToolCall.Args.CommandLine))
	if !ok {
		return neutral()
	}
	sid := session.SessionIDForKey("agy", canonCwd, event.ConversationID)
	wrapped := BuildWrappedCommand(selfBin, "agy", sid, event.ToolCall.ID, mode, mergeStderr, argv)
	return json.NewEncoder(out).Encode(map[string]any{
		"decision": "ask",
		"overwrite": map[string]any{
			"CommandLine": wrapped,
		},
	})
}
