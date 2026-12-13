package claude

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"hypercompact/internal/domain/policy"
)

func call(t *testing.T, work string, event map[string]any) string {
	t.Helper()
	event["session_id"], event["cwd"] = "claude_exit_sess", work
	in, _ := json.Marshal(event)
	var out bytes.Buffer
	if err := Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func bash(command, stdout string, exit int) map[string]any {
	return map[string]any{
		"hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_use_id": "toolu_" + command,
		"tool_input":    map[string]any{"command": command},
		"tool_response": map[string]any{"stdout": stdout, "stderr": "", "exitCode": exit, "interrupted": false},
	}
}

func stdoutOf(t *testing.T, out string) string {
	t.Helper()
	var resp struct {
		HookSpecificOutput struct {
			UpdatedToolOutput struct{ Stdout string } `json:"updatedToolOutput"`
			AdditionalContext string                  `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.HookSpecificOutput.UpdatedToolOutput.Stdout + resp.HookSpecificOutput.AdditionalContext
}

func TestPassingSuiteWithSeparateStderr(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	var suite strings.Builder
	for i := 0; i < 160; i++ {
		fmt.Fprintf(&suite, "tests/test_pipeline_%03d.py::test_component PASSED\n", i)
	}
	suite.WriteString("=== 160 passed in 0.42s ===\n")
	clean := stdoutOf(t, call(t, work, bash("pytest -v", suite.String(), 0)))
	if !strings.Contains(clean, "hypercomp show ") {
		t.Fatalf("expected passing suite fold, got %d bytes", len(clean))
	}
	event := bash("pytest -v", suite.String(), 0)
	event["tool_use_id"] = "different-call-with-stderr"
	event["tool_response"].(map[string]any)["stderr"] = "warning: keep this diagnostic"
	if got := call(t, work, event); got != "{}\n" {
		t.Fatalf("hook rewrote a passing suite with stderr: %s", got)
	}
}

func TestExitCodesPersistentFoldAndCompactionResume(t *testing.T) {
	work := t.TempDir()
	orig, _ := os.Getwd()
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(orig) }()
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	progress := strings.Repeat("    Blocking waiting for file lock on build directory\n", 120)

	// Persistent-effect commands stay wrapped, so a failing install is still folded by exec.
	pre := func(cmd string) string {
		return call(t, work, map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_use_id": "p", "tool_input": map[string]any{"command": cmd}})
	}
	if got := pre("npm install"); !strings.Contains(got, "updatedInput") {
		t.Fatalf("npm install should be wrapped: %s", got)
	}
	if got := pre("go test ./..."); !strings.Contains(got, "updatedInput") {
		t.Fatalf("go test should be wrapped: %s", got)
	}

	// A successful persistent command folds to one status line plus pointer.
	got := stdoutOf(t, call(t, work, bash("npm install", progress+"added 120 packages\n", 0)))
	if !strings.HasPrefix(got, "[hypercompact: 121 output lines folded, effect persists on disk; recover: hypercomp show ") ||
		!strings.HasSuffix(got, "]\nadded 120 packages\n") {
		t.Fatalf("persistent fold: %q", got)
	}

	// Other folds state the known exit code; >=128 warns about partial output.
	if got := stdoutOf(t, call(t, work, bash("cargo test", progress+"warning: kept\n", 0))); !strings.Contains(got, "hypercomp show ") || strings.Contains(got, "exit=") {
		t.Fatalf("exit 0 must fold without an exit note: %q", got)
	}
	var tests strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&tests, "test suite::case_%03d ... ok\n", i)
	}
	killed := stdoutOf(t, call(t, work, bash("cargo build --release", tests.String()+"test suite::slow ... FAILED\n", 143)))
	if !strings.HasPrefix(killed, "[hypercompact: exit=143; terminated by signal; output may be partial]\n") {
		t.Fatalf("signal note missing: %q", killed)
	}
	if strings.Contains(killed, "effect persists") {
		t.Fatal("failed persistent command must not use the persistent fold")
	}

	// Failure messages and shell commands can contain secrets or instructions.
	wrapped := policy.BuildWrappedCommand("/usr/local/bin/hc-hooks", "claude", "s", "c", "compact", false, false, []string{"go", "test", "command-secret"})
	if got := call(t, work, map[string]any{"hook_event_name": "PostToolUseFailure", "tool_name": "Bash", "tool_use_id": "f",
		"tool_input": map[string]any{"command": wrapped}, "error": "Exit code 1\nraw-error-secret"}); got != "{}\n" {
		t.Fatalf("PostToolUseFailure output: %s", got)
	}

	for _, trigger := range []string{"manual", "auto"} {
		pre := call(t, work, map[string]any{"hook_event_name": "PreCompact", "trigger": trigger, "custom_instructions": "manual-focus-secret"})
		for _, want := range []string{"manual focus", "decisions", "constraints", "open Hypercoop task IDs", "files", "next steps", "tests run"} {
			if !strings.Contains(pre, want) {
				t.Fatalf("%s PreCompact guidance missing %q: %q", trigger, want, pre)
			}
		}
		if json.Valid([]byte(pre)) || strings.Contains(pre, "manual-focus-secret") || strings.Contains(pre, "hypercomp show") {
			t.Fatalf("%s PreCompact must emit guidance as plain text: %q", trigger, pre)
		}
		if post := call(t, work, map[string]any{"hook_event_name": "PostCompact", "trigger": trigger, "compact_summary": "summary-secret"}); post != "{}\n" {
			t.Fatalf("%s PostCompact must stay neutral: %q", trigger, post)
		}
		ctx := stdoutOf(t, call(t, work, map[string]any{"hook_event_name": "SessionStart", "source": "compact"}))
		for _, want := range []string{"recoverable via `hypercomp show <id>`", "exit=143", "exit=1", "output may be partial"} {
			if !strings.Contains(ctx, want) {
				t.Fatalf("SessionStart after %s compaction missing %q: %q", trigger, want, ctx)
			}
		}
		for _, private := range []string{"cargo build", "command-secret", "raw-error-secret", "summary-secret", "skill_search"} {
			if strings.Contains(ctx, private) {
				t.Fatalf("SessionStart leaked %q: %q", private, ctx)
			}
		}
	}
}
