package agy

import (
	"bytes"
	"strings"
	"testing"
)

func TestHandle(t *testing.T) {
	cwd := strings.ReplaceAll(t.TempDir(), `\`, `\\`)
	cases := []struct {
		name, in string
		want     []string // substrings required in output
	}{
		{"session start", `{"hookEventName":"SessionStart"}`, []string{"injectSteps", "Hypercompact active (compact mode)"}},
		{"pretool wraps run_command", `{"hookEventName":"PreToolUse","conversationId":"c1","cwd":"` + cwd + `","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"go test ./..."}}}`, []string{`"decision":"ask"`, "CommandLine"}},
		{"pretool other tool", `{"hookEventName":"PreToolUse","conversationId":"c1","cwd":"` + cwd + `","toolCall":{"id":"t1","name":"view_file"}}`, []string{`{"decision":"ask"}`}},
		{"pretool daemon", `{"hookEventName":"PreToolUse","conversationId":"c1","cwd":"` + cwd + `","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"go test ./...","IsDaemon":true}}}`, []string{`{"decision":"ask"}`}},
		{"pretool bad cwd", `{"hookEventName":"PreToolUse","conversationId":"c1","cwd":"relative","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"go test ./..."}}}`, []string{`{"decision":"ask"}`}},
		{"post invocation no conversation", `{"hookEventName":"PostInvocation","cwd":"` + cwd + `"}`, []string{"{}"}},
		{"unknown event", `{"hookEventName":"Whatever"}`, []string{"{}"}},
		{"empty input", ``, []string{"{}"}},
		{"truncated json", `{"hookEventName":"SessionSta`, []string{"{}"}},
		{"malformed json", `{{{`, []string{"{}"}},
		{"duplicate keys", `{"hookEventName":"SessionStart","hookEventName":"PreToolUse"}`, []string{"{}"}},
		{"wrong types", `{"hookEventName":5}`, []string{"{}"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := Handle("/bin/hc", "compact", strings.NewReader(c.in), &out); err != nil {
				t.Fatal(err)
			}
			for _, w := range c.want {
				if !strings.Contains(out.String(), w) {
					t.Fatalf("output %q missing %q", out.String(), w)
				}
			}
		})
	}
}
