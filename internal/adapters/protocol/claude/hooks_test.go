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

func TestExitCodesPersistentFoldAndPostCompact(t *testing.T) {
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

	// Failures reported by PostToolUseFailure are unwrapped and restated after compaction.
	wrapped := policy.BuildWrappedCommand("/usr/local/bin/hc-hooks", "claude", "s", "c", "compact", false, false, []string{"go", "test", "./..."})
	if got := call(t, work, map[string]any{"hook_event_name": "PostToolUseFailure", "tool_name": "Bash", "tool_use_id": "f",
		"tool_input": map[string]any{"command": wrapped}, "error": "Exit code 1\n--- FAIL: TestX"}); got != "{}\n" {
		t.Fatalf("PostToolUseFailure output: %s", got)
	}
	ctx := stdoutOf(t, call(t, work, map[string]any{"hook_event_name": "PostCompact"}))
	for _, want := range []string{"recoverable via `hypercomp show <id>`", "`cargo build --release` exit=143 (signal; output may be partial)", "`go test ./...` exit=1"} {
		if !strings.Contains(ctx, want) {
			t.Fatalf("PostCompact context missing %q: %q", want, ctx)
		}
	}
}
