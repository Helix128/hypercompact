package codex

import (
	"bytes"
	"os"
	"strings"
	"testing"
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
