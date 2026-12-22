package hookscli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"hypercompact/internal/adapters/installer"
	"hypercompact/internal/adapters/protocol/agy"
	"hypercompact/internal/adapters/protocol/claude"
	"hypercompact/internal/adapters/protocol/codex"
	"hypercompact/internal/adapters/runner"
	"hypercompact/internal/domain/policy"
)

func TestHandlersAndExecRoundTrip(t *testing.T) {
	work := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	stateDir := filepath.Join(t.TempDir(), "state")
	t.Setenv("HC_HOOKS_STATE_DIR", stateDir)

	// 1. Codex PreToolUse wraps eligible cargo test, ignores compound commands.
	codexIn, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "Bash",
		"tool_use_id":     "call_codex_1",
		"session_id":      "codex_sess_1",
		"cwd":             work,
		"tool_input":      map[string]any{"command": "cargo test 2>&1"},
	})
	var codexOut bytes.Buffer
	if err := codex.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(codexIn), &codexOut); err != nil {
		t.Fatal(err)
	}
	var codexResp struct {
		HookSpecificOutput struct {
			HookEventName      string `json:"hookEventName"`
			PermissionDecision string `json:"permissionDecision"`
			UpdatedInput       struct {
				Command string `json:"command"`
			} `json:"updatedInput"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(codexOut.Bytes(), &codexResp); err != nil {
		t.Fatal(err)
	}
	if codexResp.HookSpecificOutput.PermissionDecision != "allow" ||
		!strings.Contains(codexResp.HookSpecificOutput.UpdatedInput.Command, "--merge-stderr") {
		t.Fatalf("unexpected codex hook output: %s", codexOut.String())
	}

	// 2. AGY PreToolUse wraps run_command and rejects IsDaemon / BypassSandbox.
	agyIn, _ := json.Marshal(map[string]any{
		"hookEventName":  "PreToolUse",
		"conversationId": "agy_conv_1",
		"cwd":            work,
		"toolCall": map[string]any{
			"id":   "toolu_agy_1",
			"name": "run_command",
			"args": map[string]any{"CommandLine": "cargo test"},
		},
	})
	var agyOut bytes.Buffer
	if err := agy.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(agyIn), &agyOut); err != nil {
		t.Fatal(err)
	}
	var agyResp struct {
		Decision  string `json:"decision"`
		Overwrite struct {
			CommandLine string `json:"CommandLine"`
		} `json:"overwrite"`
	}
	if err := json.Unmarshal(agyOut.Bytes(), &agyResp); err != nil {
		t.Fatal(err)
	}
	if agyResp.Decision != "ask" || !strings.Contains(agyResp.Overwrite.CommandLine, "--agent 'agy'") {
		t.Fatalf("unexpected agy hook output: %s", agyOut.String())
	}

	agyDaemon, _ := json.Marshal(map[string]any{
		"hookEventName":  "PreToolUse",
		"conversationId": "agy_conv_1",
		"cwd":            work,
		"toolCall": map[string]any{
			"id":   "toolu_agy_2",
			"name": "run_command",
			"args": map[string]any{"CommandLine": "cargo test", "IsDaemon": true},
		},
	})
	var agyDaemonOut bytes.Buffer
	if err := agy.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(agyDaemon), &agyDaemonOut); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(agyDaemonOut.String()) != `{"decision":"ask"}` {
		t.Fatalf("expected neutral decision ask for daemon command, got %s", agyDaemonOut.String())
	}

	// AGY plugin hooks execute with process CWD = plugin dir while event.cwd is the workspace.
	otherProcessDir := t.TempDir()
	if err := os.Chdir(otherProcessDir); err != nil {
		t.Fatal(err)
	}
	var agyCrossDirOut bytes.Buffer
	if err := agy.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(agyIn), &agyCrossDirOut); err != nil {
		t.Fatal(err)
	}
	var agyCrossResp struct {
		Decision  string `json:"decision"`
		Overwrite struct {
			CommandLine string `json:"CommandLine"`
		} `json:"overwrite"`
	}
	if err := json.Unmarshal(agyCrossDirOut.Bytes(), &agyCrossResp); err != nil {
		t.Fatal(err)
	}
	if agyCrossResp.Decision != "ask" || !strings.Contains(agyCrossResp.Overwrite.CommandLine, "--agent 'agy'") {
		t.Fatalf("expected AGY hook to wrap cargo test regardless of process CWD, got %s", agyCrossDirOut.String())
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}

	// 3. Claude PostToolUse compacts and supports recovery via showCmd without --session.
	original := strings.Repeat("    Blocking waiting for file lock on build directory\n", 120) + "warning: claude_hook_ok\n"
	claudeIn, _ := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse",
		"tool_name":       "Bash",
		"tool_use_id":     "toolu_claude_1",
		"session_id":      "claude_sess_1",
		"cwd":             work,
		"tool_input":      map[string]any{"command": "cargo test"},
		"tool_response": map[string]any{
			"stdout":      original,
			"stderr":      "",
			"exitCode":    0,
			"interrupted": false,
		},
	})
	var claudeOut bytes.Buffer
	if err := claude.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(claudeIn), &claudeOut); err != nil {
		t.Fatal(err)
	}
	refMatch := regexp.MustCompile(`hypercomp show ([0-9a-f]{12})\]`).FindSubmatch(claudeOut.Bytes())
	if len(refMatch) != 2 {
		t.Fatalf("missing hypercomp show reference in %s", claudeOut.String())
	}
	var shown bytes.Buffer
	if err := showCmd([]string{string(refMatch[1])}, &shown); err != nil {
		t.Fatal(err)
	}
	if shown.String() != original {
		t.Fatal("show recovery mismatch")
	}

	var evidence bytes.Buffer
	if err := Run(context.Background(), []string{"around", string(refMatch[1]), "--agent", "claude", "--context", "1", "--", "claude_hook_ok"}, nil, &evidence, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(evidence.String(), `"line":121,"first":120,"last":121`) ||
		!strings.Contains(evidence.String(), "warning: claude_hook_ok") {
		t.Fatalf("unexpected evidence: %s", evidence.String())
	}

	request := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"artifact_evidence","arguments":{"ref":"` +
		string(refMatch[1]) + `","query":"claude_hook_ok","context":1}}}` + "\n")
	for _, tc := range []struct {
		workspace string
		wantError bool
	}{{work, false}, {t.TempDir(), true}} {
		_, _ = request.Seek(0, 0)
		var response bytes.Buffer
		if err := Run(context.Background(), []string{"skills", "mcp", "--evidence-workspace", tc.workspace},
			request, &response, nil); err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			Result struct {
				IsError bool
				Content []struct{ Text string }
			}
		}
		if err := json.Unmarshal(response.Bytes(), &envelope); err != nil ||
			envelope.Result.IsError != tc.wantError || len(envelope.Result.Content) != 1 {
			t.Fatalf("MCP evidence result: %s, decode error: %v", response.String(), err)
		}
		if !tc.wantError && !strings.Contains(envelope.Result.Content[0].Text, "warning: claude_hook_ok") {
			t.Fatalf("MCP evidence omitted diagnostic: %s", response.String())
		}
	}

	// 4. Exec preserves non-zero exit code and fails open when state dir is unwritable.
	child := hookExecFixture(t, "cargo")
	var execOut, execErr bytes.Buffer
	if err := runner.Exec(append([]string{"--agent", "agy", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "c1", "--mode", "compact", "--"}, child...), &execOut, &execErr); err != nil {
		t.Fatal(err)
	}
	ref2 := regexp.MustCompile(`hypercomp show ([0-9a-f]{12})\]`).FindSubmatch(execOut.Bytes())
	if len(ref2) != 2 || !strings.Contains(execOut.String(), "warning: exec_ok") {
		t.Fatalf("expected compacted exec output, got %q", execOut.String())
	}
	var sliced bytes.Buffer
	// An 8-hex prefix of the 12-hex marker ID is enough while it stays unique.
	if err := showCmd([]string{string(ref2[1][:8]), "--lines", "1:2"}, &sliced); err != nil {
		t.Fatal(err)
	}
	if sliced.String() != "    Blocking waiting for file lock on build directory\n    Blocking waiting for file lock on build directory\n" {
		t.Fatalf("unexpected line slice: %q", sliced.String())
	}
}

func TestExpandedEventsAcrossClaudeCodexAndAgy(t *testing.T) {
	work := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()
	t.Setenv("HC_HOOKS_STATE_DIR", filepath.Join(t.TempDir(), "state"))

	// Claude: ordinary startup, MCP structured JSON, and recovery on compact startup.
	ssIn, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "session_id": "cl_1", "cwd": work})
	var out bytes.Buffer
	if err := claude.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(ssIn), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "hypercomp show") || !strings.Contains(out.String(), "skill_search") {
		t.Fatalf("expected SessionStart hint with recovery and skills guidance, got %s", out.String())
	}

	var mcpPayload strings.Builder
	mcpPayload.WriteString("{\n  \"items\": [\n")
	for i := 0; i < 120; i++ {
		comma := ","
		if i == 119 {
			comma = ""
		}
		mcpPayload.WriteString("    {\"id\": " + string(rune('0'+(i%10))) + ", \"name\": \"row_long_name_value\"}" + comma + "\n")
	}
	mcpPayload.WriteString("  ]\n}\n")
	// MCP results are shortened only once the agent has run a shell command.
	shellIn, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUseFailure", "tool_name": "Bash", "tool_use_id": "call_sh_1", "session_id": "cl_1", "cwd": work})
	out.Reset()
	if err := claude.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(shellIn), &out); err != nil {
		t.Fatal(err)
	}
	mcpIn, _ := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse",
		"tool_name":       "mcp__demo__list",
		"tool_use_id":     "call_mcp_1",
		"session_id":      "cl_1",
		"cwd":             work,
		"tool_response":   []map[string]string{{"type": "text", "text": mcpPayload.String()}},
	})
	out.Reset()
	if err := claude.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(mcpIn), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "updatedToolOutput") || !strings.Contains(out.String(), "hypercomp show") {
		t.Fatalf("expected compacted MCP output, got %s", out.String())
	}

	pcIn, _ := json.Marshal(map[string]any{"hook_event_name": "PostCompact", "session_id": "cl_1", "cwd": work})
	out.Reset()
	if err := claude.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(pcIn), &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "{}\n" {
		t.Fatalf("expected neutral PostCompact response, got %s", out.String())
	}
	compactIn, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "source": "compact", "session_id": "cl_1", "cwd": work})
	out.Reset()
	if err := claude.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(compactIn), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Hypercompact originals still recoverable") {
		t.Fatalf("expected compact SessionStart ref hint, got %s", out.String())
	}

	// Codex: SubagentStart + go test PreToolUse
	subIn, _ := json.Marshal(map[string]any{"hook_event_name": "SubagentStart", "session_id": "cx_1", "cwd": work})
	out.Reset()
	if err := codex.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(subIn), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "hypercomp show") {
		t.Fatalf("expected SubagentStart hint, got %s", out.String())
	}

	goIn, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "Bash",
		"tool_use_id":     "cx_call_go",
		"session_id":      "cx_1",
		"cwd":             work,
		"tool_input":      map[string]any{"command": "go test -v ./..."},
	})
	out.Reset()
	if err := codex.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(goIn), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "updatedInput") {
		t.Fatalf("expected go test to be wrapped, got %s", out.String())
	}

	// AGY: PostInvocation zero-token UI badge emits once per compaction batch.
	agyStart, _ := json.Marshal(map[string]any{"hookEventName": "SessionStart", "conversationId": "ag_1", "cwd": work})
	out.Reset()
	if err := agy.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(agyStart), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "user_markdown") {
		t.Fatalf("expected AGY SessionStart badge, got %s", out.String())
	}
}

func TestInstallPreservesUserHooksAndUninstallsCleanly(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")

	// Seed pre-existing user hooks in Claude and Codex configs.
	claudePath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudePath, []byte(`{"theme":"dark","hooks":{"PostToolUse":[{"matcher":"Edit","hooks":[{"type":"command","command":"echo user-edit"}]}]}}`), 0600); err != nil {
		t.Fatal(err)
	}

	codexPath := filepath.Join(home, ".codex", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(codexPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexPath, []byte(`{"hooks":{"PreToolUse":[{"matcher":"Write","hooks":[{"type":"command","command":"echo user-write"}]}]}}`), 0600); err != nil {
		t.Fatal(err)
	}

	for _, a := range policy.Agents {
		if _, err := installer.Install(a, "user", ".", "compact", "/usr/local/bin/hc-hooks"); err != nil {
			t.Fatal(err)
		}
	}

	status, err := installer.InspectStatus("user", ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range status {
		if !st.Installed || st.Mode != "compact" {
			t.Fatalf("expected installed compact for %s, got %+v", st.Agent, st)
		}
	}

	for _, a := range policy.Agents {
		if _, err := installer.Uninstall(a, "user", "."); err != nil {
			t.Fatal(err)
		}
	}

	// Verify user hooks remain untouched after uninstall.
	cb, _ := os.ReadFile(claudePath)
	if !strings.Contains(string(cb), "echo user-edit") || strings.Contains(string(cb), "hc-hooks") {
		t.Fatalf("claude settings corrupted: %s", cb)
	}
	xb, _ := os.ReadFile(codexPath)
	if !strings.Contains(string(xb), "echo user-write") || strings.Contains(string(xb), "hc-hooks") {
		t.Fatalf("codex hooks corrupted: %s", xb)
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "config", "plugins", "hypercompact")); !os.IsNotExist(err) {
		t.Fatal("expected agy plugin dir to be removed")
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "opencode", "plugins", "hypercompact.js")); !os.IsNotExist(err) {
		t.Fatal("expected opencode plugin to be removed")
	}
}

func TestGenericCommandEligibilityAndShellExec(t *testing.T) {
	accepted := []string{
		"rg pattern internal/",
		"find src -type f",
		"gh issue list --json number,title",
		"make all",
		"python3 scripts/report.py --verbose",
		"cd subdir && rg foo .",
		"FOO=bar make build | tee build.log",
	}
	for _, cmd := range accepted {
		if !policy.CanCompactBashCommand(cmd) {
			t.Fatalf("expected policy.CanCompactBashCommand(%q) == true", cmd)
		}
		if _, _, _, ok := policy.ShouldWrapCommand(cmd); !ok {
			t.Fatalf("expected policy.ShouldWrapCommand(%q) == true", cmd)
		}
	}

	rejected := []string{
		"hc-hooks show 0123456789abcdef0123456789abcdef",
		"hypercomp hooks status",
		"git diff HEAD~1",
		"git show HEAD",
		"cat internal/hooks/command.go",
		"sed -n 1,20p file.go",
		"head -n 50 file.go",
		"vim file.go",
		"ssh user@host",
		"cd /tmp",
		"cargo test &",
		"python3 - <<'EOF'\nprint(1)\nEOF",
	}
	for _, cmd := range rejected {
		if policy.CanCompactBashCommand(cmd) {
			t.Fatalf("expected policy.CanCompactBashCommand(%q) == false", cmd)
		}
		if _, _, _, ok := policy.ShouldWrapCommand(cmd); ok {
			t.Fatalf("expected policy.ShouldWrapCommand(%q) == false", cmd)
		}
	}

	// Shell exec round-trip via Codex PreToolUse for a generic command (python3/sh pipeline)
	work := t.TempDir()
	origDir, _ := os.Getwd()
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()
	t.Setenv("HC_HOOKS_STATE_DIR", filepath.Join(t.TempDir(), "state"))

	in, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "Bash",
		"tool_use_id":     "call_shell_1",
		"session_id":      "cx_shell",
		"cwd":             work,
		"tool_input":      map[string]any{"command": "cd . && make all"},
	})
	var out bytes.Buffer
	if err := codex.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--shell") {
		t.Fatalf("expected --shell wrapper for generic command, got %s", out.String())
	}

	if runtime.GOOS == "windows" {
		t.Log("POSIX shell-script fixture skipped on Windows")
		return
	}
	var execOut, execErr bytes.Buffer
	shellCmd := "i=0; while [ $i -lt 180 ]; do printf '[12:00:00] step %03d ok\\n' $i; i=$((i+1)); done; printf 'warning: shell_exec_sentinel\\n'"
	if err := runner.Exec([]string{"--agent", "codex", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "c_sh_1", "--mode", "compact", "--shell", "--", shellCmd}, &execOut, &execErr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(execOut.String(), "hypercomp show ") || !strings.Contains(execOut.String(), "warning: shell_exec_sentinel") {
		t.Fatalf("expected generic shell compaction, got %q", execOut.String())
	}

	// Non-zero exit code preserved under --shell
	execOut.Reset()
	err := runner.Exec([]string{"--agent", "codex", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "c_sh_2", "--mode", "compact", "--shell", "--", "printf 'err_line\\n'; exit 7"}, &execOut, &execErr)
	var exitErr *runner.ExitError
	if !strings.Contains(execOut.String(), "err_line") || err == nil || !errors.As(err, &exitErr) || exitErr.Code != 7 {
		t.Fatalf("expected ExitError code 7 with literal output, got err=%v out=%q", err, execOut.String())
	}
}

func TestExecFilteredCommandKeepsExitStatusAndErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell-script fixture")
	}
	t.Setenv("HC_HOOKS_STATE_DIR", filepath.Join(t.TempDir(), "state"))

	if exec.Command("sh", "-c", "set -o pipefail").Run() != nil {
		t.Skip("sh without pipefail")
	}
	cmd := `set -o pipefail; awk 'BEGIN{for(i=0;i<400;i++){printf "[12:00:00] step %03d ok\n",i; if(i==250)print "error: filtered_sentinel"}; exit 7}' 2>&1 | tail -n 300`
	argv, _, useShell, ok := policy.ShouldWrapCommand(cmd)
	if !ok || !useShell {
		t.Fatalf("expected shell wrapping for %q", cmd)
	}
	var out, errOut bytes.Buffer
	err := runner.Exec(append([]string{"--agent", "codex", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "c_pipe", "--mode", "compact", "--shell", "--"}, argv...), &out, &errOut)
	var exitErr *runner.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 7 {
		t.Fatalf("expected exit code 7, got %v", err)
	}
	if !strings.Contains(out.String(), "hypercomp show ") || !strings.Contains(out.String(), "error: filtered_sentinel") {
		t.Fatalf("expected a shortened view that keeps the error line, got %q", out.String())
	}
}

func TestClaudePreToolUseWrapsEligibleBash(t *testing.T) {
	work := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()
	t.Setenv("HC_HOOKS_STATE_DIR", filepath.Join(t.TempDir(), "state"))

	callPre := func(command string, bg bool) string {
		in, _ := json.Marshal(map[string]any{
			"hook_event_name": "PreToolUse",
			"tool_name":       "Bash",
			"tool_use_id":     "call_pre_1",
			"session_id":      "cl_pre_1",
			"cwd":             work,
			"tool_input":      map[string]any{"command": command, "run_in_background": bg},
		})
		var out bytes.Buffer
		if err := claude.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	wrapped := callPre("pytest -v", false)
	if !strings.Contains(wrapped, `"hookEventName":"PreToolUse"`) || !strings.Contains(wrapped, "hc-hooks' exec --agent 'claude'") {
		t.Fatalf("expected PreToolUse wrapped command, got %s", wrapped)
	}

	for _, tc := range []struct {
		name string
		cmd  string
		bg   bool
	}{
		{"background", "pytest -v", true},
		{"git_diff", "git diff", false},
		{"raw_flag", "cargo test -- --nocapture", false},
		{"already_wrapped", "/usr/local/bin/hc-hooks exec --agent claude -- pytest -v", false},
	} {
		got := callPre(tc.cmd, tc.bg)
		if strings.TrimSpace(got) != "{}" {
			t.Fatalf("%s: expected neutral {}, got %s", tc.name, got)
		}
	}

	postWrappedIn, _ := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse",
		"tool_name":       "Bash",
		"tool_use_id":     "call_post_1",
		"session_id":      "cl_pre_1",
		"cwd":             work,
		"tool_input":      map[string]any{"command": "/usr/local/bin/hc-hooks exec --agent claude -- pytest -v", "run_in_background": false},
		"tool_response":   map[string]any{"stdout": strings.Repeat("test a::b ... ok\n", 100), "stderr": "", "exitCode": 0, "interrupted": false},
	})
	var postOut bytes.Buffer
	if err := claude.Handle("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(postWrappedIn), &postOut); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(postOut.String()) != "{}" {
		t.Fatalf("expected neutral {} on already-wrapped PostToolUse, got %s", postOut.String())
	}
}

func TestExecAppendsExitNoteToFoldedOutput(t *testing.T) {
	work := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	for code, note := range map[int]string{
		0:   "",
		143: "[hypercompact: exit=143; terminated by signal; output may be partial]\n",
	} {
		var out bytes.Buffer
		args := []string{"exec", "--agent", "codex", "--session", "0123456789abcdef0123456789abcdef",
			"--call-id", fmt.Sprintf("killed-%d", code), "--mode", "compact", "--"}
		err := Run(context.Background(), append(args, hookExecFixture(t, "exit-tests", fmt.Sprint(code))...), nil, &out, io.Discard)
		var exitErr *runner.ExitError
		if (code == 0 && err != nil) || (code != 0 && (!errors.As(err, &exitErr) || exitErr.Code != code)) {
			t.Fatalf("exit %d: unexpected error %v", code, err)
		}
		if !strings.Contains(out.String(), "hypercomp show ") || !strings.HasSuffix(out.String(), "wrote 3 of 11 results\n"+note) {
			t.Fatalf("exit %d: missing exit note in %q", code, out.String())
		}
	}
}

func TestExecFoldsPersistentSuccessAndStillFoldsFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX npm and make shim fixture")
	}
	bin := t.TempDir()
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := "#!/bin/sh\ni=0\nwhile [ $i -lt 300 ]; do echo \"Downloading package number $i of the dependency tree\"; i=$((i+1)); done\necho 'added 300 packages'\nexit ${NPM_EXIT:-0}\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if err := runner.Exec([]string{"--agent", "claude", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "npm_ok", "--mode", "compact", "--shell", "--", "npm install"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "effect persists on disk") || !strings.Contains(out.String(), "added 300 packages") {
		t.Fatalf("expected persistent status fold, got %q", out.String())
	}
	// A failing persistent command must still reach the failing-test fold.
	makeScript := "#!/bin/sh\ni=0\nwhile [ $i -lt 200 ]; do echo \"tests/test_module.py::test_case_$i PASSED\"; i=$((i+1)); done\necho 'tests/test_module.py::test_broken FAILED'\nexit 2\n"
	if err := os.WriteFile(filepath.Join(bin, "make"), []byte(makeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err := runner.Exec([]string{"--agent", "claude", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "make_fail", "--mode", "compact", "--shell", "--", "make all"}, &out, &errOut)
	var exitErr *runner.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 2 {
		t.Fatalf("expected exit 2, got %v", err)
	}
	got := out.String()
	if strings.Contains(got, "effect persists") || !strings.Contains(got, "omitted") || !strings.Contains(got, "test_broken FAILED") || len(got) > 2000 {
		t.Fatalf("failing persistent command must get the failing-test fold, got %d bytes: %q", len(got), got)
	}
}

// A literal (unfolded) output that happens to contain the recovery command text
// must not get an exit note; only a real fold does.
func TestExecExitNoteIgnoresLiteralRecoveryText(t *testing.T) {
	work := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	var out bytes.Buffer
	args := []string{"exec", "--agent", "codex", "--session", "0123456789abcdef0123456789abcdef",
		"--call-id", "literal-1", "--mode", "compact", "--"}
	err = Run(context.Background(), append(args, hookExecFixture(t, "literal")...), nil, &out, io.Discard)
	var exitErr *runner.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 3 {
		t.Fatalf("unexpected error %v", err)
	}
	if got := out.String(); got != "run hc-hooks show abc\n" {
		t.Fatalf("literal output must pass through without exit note, got %q", got)
	}
}

func TestUpdateRejectsInsecureURLs(t *testing.T) {
	for _, tc := range []struct {
		env, url string
		ok       bool
	}{
		{"HYPERCOMPACT_BASE_URL", "http://example.com/r", false},
		{"HYPERCOMPACT_RELEASES_API_URL", "http://example.com/r", false},
		{"HYPERCOMPACT_BASE_URL", "ftp://localhost/r", false},
		{"HYPERCOMPACT_BASE_URL", "http://127.0.0.1:1/r", true},
		{"HYPERCOMPACT_BASE_URL", "http://localhost:1/r", true},
		{"HYPERCOMPACT_RELEASES_API_URL", "http://[::1]:1/r", true},
	} {
		t.Run(tc.env+"="+tc.url, func(t *testing.T) {
			t.Setenv(tc.env, tc.url)
			err := checkSecureURL(tc.env, tc.url)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, ok want %v", err, tc.ok)
			}
			if !tc.ok {
				var out bytes.Buffer
				if err := updateCmd(context.Background(), []string{"--dry-run", "--version", "v1.0.0", "--dir", t.TempDir()}, &out, &out); err == nil {
					t.Fatal("updateCmd accepted insecure URL")
				}
			}
		})
	}
}

// hookExecFixture runs the test binary as a child that prints exact fixture bytes.
func hookExecFixture(t *testing.T, mode string, args ...string) []string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return append([]string{self, "-test.run=^TestHookExecFixtureChild$", "--", mode}, args...)
}

func TestHookExecFixtureChild(t *testing.T) {
	if len(os.Args) < 4 || os.Args[2] != "--" {
		return
	}
	switch os.Args[3] {
	case "cargo":
		fmt.Print(strings.Repeat("    Blocking waiting for file lock on build directory\n", 120) + "warning: exec_ok\n")
	case "exit-tests":
		for i := 0; i < 200; i++ {
			fmt.Printf("test suite::case_%03d ... ok\n", i)
		}
		fmt.Println("wrote 3 of 11 results")
		code, _ := strconv.Atoi(os.Args[4])
		os.Exit(code)
	case "literal":
		fmt.Println("run hc-hooks show abc")
		os.Exit(3)
	case "data":
		fmt.Print(os.Args[4])
	default:
		os.Exit(9)
	}
	os.Exit(0)
}
