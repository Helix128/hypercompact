package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"hypercompact/internal/adapters/hookenv"
	app "hypercompact/internal/application/hooks"
	"hypercompact/internal/domain/session"
)

func TestHandle(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cwd = strings.ReplaceAll(cwd, `\`, `\\`)
	ev := func(rest string) string { return `{"session_id":"s1","cwd":"` + cwd + `",` + rest + `}` }
	cases := []struct {
		name, in string
		want     []string
		neutral  bool
	}{
		{"session start", ev(`"hook_event_name":"SessionStart"`), []string{"hookSpecificOutput", "SessionStart"}, false},
		{"subagent start", ev(`"hook_event_name":"SubagentStart"`), []string{"SubagentStart", "Hypercompact active"}, false},
		{"pretool wraps Bash", ev(`"hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"u1","tool_input":{"command":"go test ./..."}`), []string{`"permissionDecision":"allow"`, "updatedInput"}, false},
		{"pretool non-Bash", ev(`"hook_event_name":"PreToolUse","tool_name":"Read","tool_use_id":"u1"`), nil, true},
		{"pretool missing id", ev(`"hook_event_name":"PreToolUse","tool_name":"Bash"`), nil, true},
		{"unknown event", ev(`"hook_event_name":"Nope"`), nil, true},
		{"missing session", `{"hook_event_name":"SessionStart","cwd":"` + cwd + `"}`, nil, true},
		{"foreign cwd", `{"hook_event_name":"SessionStart","session_id":"s1","cwd":"/definitely/not/here"}`, nil, true},
		{"empty input", ``, nil, true},
		{"truncated json", `{"hook_event_name":"SessionSt`, nil, true},
		{"malformed json", `[[[`, nil, true},
		{"duplicate keys", ev(`"hook_event_name":"SessionStart","hook_event_name":"SessionStart"`), nil, true},
		{"wrong types", `{"session_id":7}`, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := Handle("/bin/hc", "compact", strings.NewReader(c.in), &out); err != nil {
				t.Fatal(err)
			}
			if c.neutral && out.String() != "{}\n" {
				t.Fatalf("want neutral, got %q", out.String())
			}
			for _, w := range c.want {
				if !strings.Contains(out.String(), w) {
					t.Fatalf("output %q missing %q", out.String(), w)
				}
			}
		})
	}
}

func TestCompactionRestoresBoundedSessionEvidence(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	root, err := hookenv.StateRootForAgent("codex")
	if err != nil {
		t.Fatal(err)
	}
	sid := session.SessionIDForKey("codex", work, "codex-session")
	open := hookenv.OpenSession(root, work, sid, "codex|compact", true)
	for i := 0; i < 10; i++ {
		original := strings.Repeat("    Blocking waiting for file lock on build directory\n", 120) + fmt.Sprintf("warning: private output %d\n", i)
		view, err := app.Project(open, "compact", fmt.Sprintf("call-%d", i), "", original, false)
		if err != nil || view == original {
			t.Fatalf("seed recoverable output: %v", err)
		}
	}
	app.RecordFailure(open, 137)
	legacy, err := open()
	if err != nil {
		t.Fatal(err)
	}
	err = legacy.(app.FailureLog).RecordFailure("private legacy command", 1)
	_ = legacy.Close()
	if err != nil {
		t.Fatal(err)
	}

	call := func(event, source, sessionID string) string {
		t.Helper()
		payload, err := json.Marshal(map[string]string{
			"hook_event_name": event, "source": source, "session_id": sessionID, "cwd": work,
		})
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := Handle("/bin/hc", "compact", bytes.NewReader(payload), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	for _, event := range []string{"PreCompact", "PostCompact"} {
		if got := call(event, "", "codex-session"); got != "{}\n" {
			t.Fatalf("%s must return neutral output: %q", event, got)
		}
	}
	start := call("SessionStart", "compact", "codex-session")
	if !strings.Contains(start, "still recoverable") || !strings.Contains(start, "exit=137") || strings.Contains(start, "private") || !strings.Contains(start, "exit=1.") {
		t.Fatalf("invalid session evidence: %s", start)
	}
	s, err := open()
	if err != nil {
		t.Fatal(err)
	}
	refs, err := s.RecentRefs(0)
	stats := s.Stats()
	_ = s.Close()
	if err != nil || len(refs) != 10 || stats.PreCompact != 1 || stats.PostCompact != 1 {
		t.Fatalf("invalid fixture: %v, %+v, %v", refs, stats, err)
	}
	count := 0
	for _, ref := range refs {
		count += strings.Count(start, ref)
	}
	if count != 8 {
		t.Fatalf("expected eight references, got %d in %q", count, start)
	}
	if got := call("SessionStart", "compact", "other-session"); got != "{}\n" {
		t.Fatalf("session isolation: %q", got)
	}
	if got := call("SessionStart", "resume", "codex-session"); !strings.Contains(got, "skill_search") || strings.Contains(got, "still recoverable") || strings.Contains(got, "exit=137") {
		t.Fatalf("ordinary SessionStart: %q", got)
	}
}
