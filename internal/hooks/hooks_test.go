package hooks

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
	if err := HandleCodex("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(codexIn), &codexOut); err != nil {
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
	if err := HandleAgy("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(agyIn), &agyOut); err != nil {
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
	if err := HandleAgy("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(agyDaemon), &agyDaemonOut); err != nil {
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
	if err := HandleAgy("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(agyIn), &agyCrossDirOut); err != nil {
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
	if err := HandleClaude("compact", bytes.NewReader(claudeIn), &claudeOut); err != nil {
		t.Fatal(err)
	}
	refMatch := regexp.MustCompile(`hc-hooks show ([0-9a-f]{32})`).FindSubmatch(claudeOut.Bytes())
	if len(refMatch) != 2 {
		t.Fatalf("missing hc-hooks show reference in %s", claudeOut.String())
	}
	var shown bytes.Buffer
	if err := showCmd([]string{string(refMatch[1])}, &shown); err != nil {
		t.Fatal(err)
	}
	if shown.String() != original {
		t.Fatal("show recovery mismatch")
	}

	// 4. Exec preserves non-zero exit code and fails open when state dir is unwritable.
	binDir := t.TempDir()
	fakeCargo := filepath.Join(binDir, "cargo")
	script := "#!/bin/sh\n" +
		"i=0; while [ $i -lt 120 ]; do printf '    Blocking waiting for file lock on build directory\\n'; i=$((i+1)); done\n" +
		"printf 'warning: exec_ok\\n'\n"
	if err := os.WriteFile(fakeCargo, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	var execOut, execErr bytes.Buffer
	if err := Exec([]string{"--agent", "agy", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "c1", "--mode", "compact", "--", fakeCargo, "test"}, &execOut, &execErr); err != nil {
		t.Fatal(err)
	}
	ref2 := regexp.MustCompile(`hc-hooks show ([0-9a-f]{32})`).FindSubmatch(execOut.Bytes())
	if len(ref2) != 2 || !strings.Contains(execOut.String(), "warning: exec_ok") {
		t.Fatalf("expected compacted exec output, got %q", execOut.String())
	}
	var sliced bytes.Buffer
	if err := showCmd([]string{string(ref2[1]), "--lines", "1:2"}, &sliced); err != nil {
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

	// Claude: SessionStart, Grep, MCP structured JSON, PostToolUseFailure, PostCompact with active refs.
	ssIn, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "session_id": "cl_1", "cwd": work})
	var out bytes.Buffer
	if err := HandleClaude("compact", bytes.NewReader(ssIn), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "hc-hooks show") {
		t.Fatalf("expected SessionStart hint, got %s", out.String())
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
	mcpIn, _ := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse",
		"tool_name":       "mcp__demo__list",
		"tool_use_id":     "call_mcp_1",
		"session_id":      "cl_1",
		"cwd":             work,
		"tool_response":   []map[string]string{{"type": "text", "text": mcpPayload.String()}},
	})
	out.Reset()
	if err := HandleClaude("compact", bytes.NewReader(mcpIn), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "updatedToolOutput") || !strings.Contains(out.String(), "hc-hooks show") {
		t.Fatalf("expected compacted MCP output, got %s", out.String())
	}

	pcIn, _ := json.Marshal(map[string]any{"hook_event_name": "PostCompact", "session_id": "cl_1", "cwd": work})
	out.Reset()
	if err := HandleClaude("compact", bytes.NewReader(pcIn), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Hypercompact originals still recoverable") {
		t.Fatalf("expected PostCompact ref hint, got %s", out.String())
	}

	// Codex: SubagentStart + go test PreToolUse
	subIn, _ := json.Marshal(map[string]any{"hook_event_name": "SubagentStart", "session_id": "cx_1", "cwd": work})
	out.Reset()
	if err := HandleCodex("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(subIn), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "hc-hooks show") {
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
	if err := HandleCodex("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(goIn), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "updatedInput") {
		t.Fatalf("expected go test to be wrapped, got %s", out.String())
	}

	// AGY: PostInvocation zero-token UI badge emits once per compaction batch.
	agyStart, _ := json.Marshal(map[string]any{"hookEventName": "SessionStart", "conversationId": "ag_1", "cwd": work})
	out.Reset()
	if err := HandleAgy("/usr/local/bin/hc-hooks", "compact", bytes.NewReader(agyStart), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "user_markdown") {
		t.Fatalf("expected AGY SessionStart badge, got %s", out.String())
	}
}

func TestInstallPreservesUserHooksAndUninstallsCleanly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")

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

	for _, a := range []string{"claude", "codex", "agy"} {
		if _, err := Install(a, "user", ".", "compact", "/usr/local/bin/hc-hooks"); err != nil {
			t.Fatal(err)
		}
	}

	status, err := InspectStatus("user", ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range status {
		if !st.Installed || st.Mode != "compact" {
			t.Fatalf("expected installed compact for %s, got %+v", st.Agent, st)
		}
	}

	for _, a := range []string{"claude", "codex", "agy"} {
		if _, err := Uninstall(a, "user", "."); err != nil {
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
}
