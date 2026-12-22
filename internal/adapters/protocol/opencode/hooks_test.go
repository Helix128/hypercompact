package opencode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func call(t *testing.T, work string, event map[string]any) map[string]json.RawMessage {
	t.Helper()
	event["session_id"], event["cwd"] = "ses_opencode", work
	in, _ := json.Marshal(event)
	var out bytes.Buffer
	if err := Handle("/usr/local/bin/hypercomp", "compact", bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	var resp map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("bad response %q: %v", out.String(), err)
	}
	return resp
}

func setup(t *testing.T) string {
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	return work
}

func suite() string {
	var b strings.Builder
	for i := 0; i < 160; i++ {
		fmt.Fprintf(&b, "tests/test_pipeline_%03d.py::test_component PASSED\n", i)
	}
	b.WriteString("=== 160 passed in 0.42s ===\n")
	return b.String()
}

func shell(id, command, output string, exit int) map[string]any {
	return map[string]any{
		"hook_event_name": "PostToolUse", "tool_name": "shell", "tool_use_id": id,
		"tool_input": map[string]any{"command": command},
		"tool_response": map[string]any{
			"output":  map[string]any{"exitCode": exit, "wallTimeSeconds": 0.4, "output": output},
			"content": []any{map[string]any{"type": "text", "text": output}, map[string]any{"type": "text", "text": fmt.Sprintf("Exit code: %d", exit)}},
		},
	}
}

func parts(t *testing.T, resp map[string]json.RawMessage) []textPart {
	t.Helper()
	var p []textPart
	if raw, ok := resp["content"]; ok {
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestShellFoldKeepsExitPart(t *testing.T) {
	work := setup(t)
	out := suite()
	p := parts(t, call(t, work, shell("toolu_1", "pytest -v", out, 0)))
	if len(p) != 2 || !strings.Contains(p[0].Text, "hypercomp show ") || len(p[0].Text) >= len(out) {
		t.Fatalf("expected folded first part, got %+v", p)
	}
	if p[1].Text != "Exit code: 0" {
		t.Fatalf("exit part changed: %+v", p[1])
	}
}

func TestShellIneligibleOrMismatchedStaysNeutral(t *testing.T) {
	work := setup(t)
	out := suite()
	if resp := call(t, work, shell("toolu_2", "cat big.txt", out, 0)); len(resp) != 0 {
		t.Fatalf("ineligible command changed: %v", resp)
	}
	ev := shell("toolu_3", "pytest -v", out, 0)
	ev["tool_response"].(map[string]any)["content"] = []any{map[string]any{"type": "text", "text": "different"}}
	if resp := call(t, work, ev); len(resp) != 0 {
		t.Fatalf("mismatched content changed: %v", resp)
	}
	bg := shell("toolu_4", "pytest -v", out, 0)
	bg["tool_input"].(map[string]any)["background"] = true
	if resp := call(t, work, bg); len(resp) != 0 {
		t.Fatalf("background command changed: %v", resp)
	}
}

func TestSearchAndMCPFold(t *testing.T) {
	work := setup(t)
	var b strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&b, "/repo/internal/pkg%03d/file.go:%d: func Handler%03d() error\n", i/20, i, i)
	}
	text := b.String()
	for _, ev := range []map[string]any{
		{"hook_event_name": "PostToolUse", "tool_name": "grep", "tool_use_id": "toolu_g",
			"tool_response": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}},
		{"hook_event_name": "PostToolUse", "tool_name": "srv_tool", "tool_use_id": "toolu_m", "mcp": true,
			"tool_response": map[string]any{"output": text, "content": text}},
	} {
		p := parts(t, call(t, work, ev))
		if len(p) != 1 || len(p[0].Text) >= len(text) {
			t.Fatalf("%s: expected fold, got %d parts", ev["tool_name"], len(p))
		}
	}
	other := map[string]any{"hook_event_name": "PostToolUse", "tool_name": "read", "tool_use_id": "toolu_r",
		"tool_response": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}}
	if resp := call(t, work, other); len(resp) != 0 {
		t.Fatalf("read tool changed: %v", resp)
	}
}

func TestSessionAndCompactionText(t *testing.T) {
	work := setup(t)
	var s string
	if err := json.Unmarshal(call(t, work, map[string]any{"hook_event_name": "SessionStart"})["system"], &s); err != nil || !strings.Contains(s, "hypercompact-skills") {
		t.Fatalf("session text = %q, %v", s, err)
	}
	if err := json.Unmarshal(call(t, work, map[string]any{"hook_event_name": "PreCompact"})["system"], &s); err != nil || !strings.HasPrefix(s, CompactionGuidance) {
		t.Fatalf("compaction text = %q, %v", s, err)
	}
	if resp := call(t, work, map[string]any{"hook_event_name": "PostToolUseFailure", "tool_name": "shell"}); len(resp) != 0 {
		t.Fatalf("failure response = %v", resp)
	}
}

func TestMalformedAndForeignCwdStayNeutral(t *testing.T) {
	work := setup(t)
	for _, in := range []string{"", "not json", `{"hook_event_name":"SessionStart"}`} {
		var out bytes.Buffer
		if err := Handle("hc", "compact", strings.NewReader(in), &out); err != nil || out.String() != "{}\n" {
			t.Fatalf("%q -> %q, %v", in, out.String(), err)
		}
	}
	if resp := call(t, t.TempDir(), shell("toolu_x", "pytest -v", suite(), 0)); len(resp) != 0 {
		t.Fatalf("foreign cwd changed: %v", resp)
	}
	_ = work
}

func TestSessionTextIsConstantAcrossSessions(t *testing.T) {
	text := func(sid string) []byte {
		work := t.TempDir()
		t.Chdir(work)
		t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
		in, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "session_id": sid, "cwd": work})
		var out bytes.Buffer
		if err := Handle("/usr/local/bin/hypercomp", "compact", bytes.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		var resp map[string]json.RawMessage
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp["system"]
	}
	a, b := text("ses_one"), text("ses_two")
	if len(a) == 0 || !bytes.Equal(a, b) {
		t.Fatalf("session text differs:\n%s\n%s", a, b)
	}
	if !strings.Contains(string(a), "artifact_evidence") {
		t.Fatalf("missing shell-less recovery hint: %s", a)
	}
}

func TestWebResultsStayWholeAndSearchNeedsNoShell(t *testing.T) {
	work := setup(t)
	var b strings.Builder
	for i := range 200 {
		fmt.Fprintf(&b, "internal/very/long/package/path/sub_%d/file_%03d.go\n", i%6, i)
	}
	event := func(tool string) map[string]any {
		return map[string]any{
			"hook_event_name": "PostToolUse", "tool_name": tool, "tool_use_id": "id_" + tool,
			"tool_response": map[string]any{"content": []any{map[string]any{"type": "text", "text": b.String()}}},
		}
	}
	// An older installed plugin still sends web results to the hook.
	for _, tool := range []string{"webfetch", "websearch"} {
		if resp := call(t, work, event(tool)); len(resp) != 0 {
			t.Fatalf("%s was changed: %v", tool, resp)
		}
	}
	if len(parts(t, call(t, work, event("grep")))) != 1 {
		t.Fatal("search result not shortened without a shell call")
	}
}
