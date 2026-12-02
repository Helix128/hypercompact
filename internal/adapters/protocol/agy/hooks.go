package agy

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"hypercompact/internal/adapters/hookenv"
	"hypercompact/internal/adapters/protocol/strictjson"
	app "hypercompact/internal/application/hooks"
	"hypercompact/internal/domain/session"
)

// HandleAgy consumes Antigravity (agy) camelCase lifecycle JSON and emits official responses.
func Handle(selfBin, mode string, in io.Reader, out io.Writer) error {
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
	body, err := hookenv.ReadBounded(in)
	if err != nil || strictjson.ValidateJSON(body) != nil || json.Unmarshal(body, &peek) != nil {
		_, e := io.WriteString(out, "{}\n")
		return e
	}

	switch peek.Event {
	case "SessionStart":
		return json.NewEncoder(out).Encode(map[string]any{
			"injectSteps": []any{
				map[string]any{
					"systemMessage": map[string]any{
						"systemMessage": hookenv.SessionRecoveryHint,
						"metadata": map[string]any{
							"user_markdown": fmt.Sprintf("_Hypercompact active (%s mode)_", mode),
						},
					},
				},
			},
		})
	case "PostInvocation":
		canonCwd, ok := hookenv.CanonAbsDir(peek.Cwd)
		if !ok || peek.ConversationID == "" {
			_, e := io.WriteString(out, "{}\n")
			return e
		}
		root, err := hookenv.StateRootForAgent("agy")
		if err != nil {
			_, e := io.WriteString(out, "{}\n")
			return e
		}
		sid := session.SessionIDForKey("agy", canonCwd, peek.ConversationID)
		st, ok := app.Report(hookenv.OpenSession(root, canonCwd, sid, "agy|"+mode, false))
		if !ok {
			_, e := io.WriteString(out, "{}\n")
			return e
		}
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
		canonCwd, ok := hookenv.CanonAbsDir(peek.Cwd)
		if !ok {
			return neutral()
		}
		sid := session.SessionIDForKey("agy", canonCwd, peek.ConversationID)
		wrapped, ok := app.PlanCommand(strings.TrimSpace(peek.ToolCall.Args.CommandLine), selfBin, "agy", sid, peek.ToolCall.ID, mode)
		if !ok {
			return neutral()
		}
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
