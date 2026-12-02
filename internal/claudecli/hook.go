package claudecli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"hypercompact/internal/messages"
	"hypercompact/internal/session"
)

// Exact cargo invocations avoid treating a compound command, re-read or running process
// as a completed build. Cargo progress may be redirected to stdout by the caller.
var cargoCommand = regexp.MustCompile(`^(?:/[A-Za-z0-9_./-]+/)?cargo (?:build|check|test)(?: [A-Za-z0-9_.=/:-]+)*(?: 2>&1)?$`)

func hook(in io.Reader, out io.Writer) error {
	neutral := func() error { _, e := io.WriteString(out, "{}\n"); return e }
	if os.Getenv("HC_CLAUDE_SESSION") == "" {
		return neutral()
	}
	body, err := readBounded(in)
	if err != nil || messages.ValidateJSON(body) != nil {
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
	if json.Unmarshal(body, &event) != nil {
		return neutral()
	}
	if event.Event == "PreCompact" || event.Event == "PostCompact" {
		s, e := open()
		if e != nil {
			return neutral()
		}
		defer s.Close()
		p, e := policyOf(s)
		if e == nil && p.writer == "hook" && event.Session == p.native {
			_ = s.UpdateStats(func(v *session.Stats) {
				if event.Event == "PreCompact" {
					v.PreCompact++
				} else {
					v.PostCompact++
				}
			})
		}
		return neutral()
	}
	if event.Event != "PostToolUse" || event.Name != "Bash" ||
		event.ID == "" || event.Input.Background || !cargoCommand.MatchString(event.Input.Command) {
		return neutral()
	}
	work, err := os.Getwd()
	if err != nil {
		return neutral()
	}
	cwd, err := filepath.EvalSymlinks(event.Cwd)
	if err != nil {
		return neutral()
	}
	work, err = filepath.EvalSymlinks(work)
	if err != nil || cwd != work {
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
	s, err := open()
	if err != nil {
		return neutral()
	}
	defer s.Close()
	p, err := policyOf(s)
	if err != nil || p.writer != "hook" || p.native != event.Session {
		return neutral()
	}
	result := stdout
	if p.mode == "compact" {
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
	return json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PostToolUse", "updatedToolOutput": r}})
}

func validBeta(s string) bool {
	if s == "" {
		return true
	}
	if len(s) > 1024 {
		return false
	}
	for _, value := range strings.Split(s, ",") {
		if value == "" {
			return false
		}
		for _, c := range value {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
