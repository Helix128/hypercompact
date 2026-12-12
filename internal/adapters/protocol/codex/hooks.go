package codex

import (
	"encoding/json"
	"io"
	"path/filepath"
	"runtime"
	"strings"

	"hypercompact/internal/adapters/hookenv"
	"hypercompact/internal/adapters/protocol/strictjson"
	app "hypercompact/internal/application/hooks"
	"hypercompact/internal/domain/policy"
	"hypercompact/internal/domain/session"
)

// HandleCodex consumes Codex CLI lifecycle JSON and emits official hook responses.
func Handle(selfBin, mode string, in io.Reader, out io.Writer) error {
	return HandleWithRouter(selfBin, mode, false, in, out)
}

func HandleWithRouter(selfBin, mode string, router bool, in io.Reader, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{}\n"); return e }
	body, err := hookenv.ReadBounded(in)
	if err != nil || strictjson.ValidateJSON(body) != nil {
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
	if json.Unmarshal(body, &event) != nil || event.Session == "" || !hookenv.SameCwd(event.Cwd) {
		return neutral()
	}
	sid := session.SessionIDForKey("codex", event.Cwd, event.Session)

	switch event.Event {
	case "SessionStart":
		return json.NewEncoder(out).Encode(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "SessionStart",
				"additionalContext": hookenv.SessionStartContext,
			},
		})
	case "SubagentStart":
		return json.NewEncoder(out).Encode(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "SubagentStart",
				"additionalContext": "Hypercompact active: keep subagent results concise with exact paths and line numbers; use `hypercomp show <id> --lines A:B` if a tool output is folded.",
			},
		})
	case "PreCompact", "PostCompact":
		if root, err := hookenv.StateRootForAgent("codex"); err == nil {
			_, manifest := app.EventWithCheckpoint(hookenv.OpenSession(root, ".", sid, "codex|"+mode, true), event.Event, router)
			if router && manifest != "" {
				return json.NewEncoder(out).Encode(map[string]any{
					"hookSpecificOutput": map[string]any{
						"hookEventName":     event.Event,
						"additionalContext": manifest,
					},
				})
			}
		}
		return neutral()
	case "PreToolUse":
		if event.Name != "Bash" || event.ID == "" {
			return neutral()
		}
		var wrapped string
		var ok bool
		if runtime.GOOS == "windows" && filepath.IsAbs(selfBin) {
			// Do not apply the Bash parser to PowerShell evaluation syntax.
			// Wrap simple external invocations and let PowerShell handle their
			// shell shims and Windows path syntax.
			command := strings.TrimSpace(event.Input.Command)
			if policy.CanCompactBashCommand(command) && !strings.ContainsAny(command, "`$;|&<>\r\n\"'") {
				wrapped = policy.BuildPowerShellWrappedCommand(selfBin, "codex", sid, event.ID, mode, false, true, []string{command})
				ok = true
			}
		} else {
			wrapped, ok = app.PlanCommand(event.Input.Command, selfBin, "codex", sid, event.ID, mode)
		}
		if !ok {
			return neutral()
		}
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
