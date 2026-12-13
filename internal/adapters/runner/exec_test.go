//go:build !windows

package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"hypercompact/internal/adapters/protocol/codex"
	"hypercompact/internal/domain/session"
)

func TestExecReport(t *testing.T) {
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	base := []string{"--agent", "claude", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "c1"}
	with := func(extra ...string) []string { return append(append([]string{}, base...), extra...) }

	tests := []struct {
		name       string
		args       []string
		wantOut    string
		wantErrOut string
		wantCode   int // 0 = no ExitError
		wantErr    bool
	}{
		{name: "success observe", args: with("--mode", "observe", "--", "echo", "hi"), wantOut: "hi"},
		{name: "exit code propagated", args: with("--shell", "--", "echo out; exit 3"), wantOut: "out", wantCode: 3, wantErr: true},
		{name: "stderr separate", args: with("--shell", "--", "echo err >&2"), wantErrOut: "err"},
		{name: "merge stderr", args: with("--merge-stderr", "--shell", "--", "echo err >&2"), wantOut: "err"},
		{name: "missing command", args: base, wantErr: true},
		{name: "bad agent", args: []string{"--agent", "nope", "--session", "s", "--call-id", "c", "--", "echo"}, wantErr: true},
		{name: "bad mode", args: with("--mode", "weird", "--", "echo", "x"), wantErr: true},
		{name: "missing session", args: []string{"--agent", "claude", "--call-id", "c", "--", "echo"}, wantErr: true},
		{name: "unknown flag", args: with("--bogus", "--", "echo"), wantErr: true},
		{name: "nonexistent binary", args: with("--", "/nonexistent/binary-xyz"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			_, err := ExecReport(tt.args, &out, &errOut)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantCode != 0 {
				var ee *ExitError
				if !errors.As(err, &ee) || ee.Code != tt.wantCode {
					t.Fatalf("err = %v, want ExitError code %d", err, tt.wantCode)
				}
			}
			if tt.wantOut != "" && !strings.Contains(out.String(), tt.wantOut) {
				t.Fatalf("stdout %q missing %q", out.String(), tt.wantOut)
			}
			if tt.wantErrOut != "" && !strings.Contains(errOut.String(), tt.wantErrOut) {
				t.Fatalf("stderr %q missing %q", errOut.String(), tt.wantErrOut)
			}
		})
	}
}

func TestExecWrapper(t *testing.T) {
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	var out bytes.Buffer
	if err := Exec([]string{"--agent", "codex", "--session", "s", "--call-id", "c", "--", "echo", "ok"}, &out, &out); err != nil || !strings.Contains(out.String(), "ok") {
		t.Fatalf("got (%q, %v)", out.String(), err)
	}
	if err := Exec(nil, &out, &out); err == nil {
		t.Fatal("want usage error")
	}
}

func TestExecOverflowPassesThrough(t *testing.T) {
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	const key = "runner-resume"
	sid := session.SessionIDForKey("codex", cwd, key)
	var out bytes.Buffer
	args := []string{"--agent", "codex", "--session", sid, "--call-id", "c", "--", "sh", "-c", "head -c 1100000 /dev/zero | tr '\\0' a; exit 2"}
	folded, err := ExecReport(args, &out, &bytes.Buffer{})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 2 || folded || out.Len() != 1100000 {
		t.Fatalf("folded=%v err=%v len=%d", folded, err, out.Len())
	}
	args = []string{"--agent", "codex", "--session", sid, "--call-id", "d", "--", "sh", "-c", "printf private-command-output; exit 7"}
	out.Reset()
	if err := Exec(args, &out, &bytes.Buffer{}); !errors.As(err, &ee) || ee.Code != 7 || out.String() != "private-command-output" {
		t.Fatalf("regular failure: err=%v output=%q", err, out.String())
	}
	args = []string{"--agent", "codex", "--session", sid, "--call-id", "missing", "--", filepath.Join(t.TempDir(), "private-missing-command")}
	if err := Exec(args, &out, &bytes.Buffer{}); !errors.As(err, &ee) || ee.Code != 127 {
		t.Fatalf("launch failure: %v", err)
	}
	payload, err := json.Marshal(map[string]string{"hook_event_name": "SessionStart", "source": "compact", "session_id": key, "cwd": cwd})
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := codex.Handle("hypercomp", "compact", bytes.NewReader(payload), &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "exit=2, exit=7, exit=127") || strings.Contains(got, "private-") {
		t.Fatalf("Codex compact SessionStart: %s", got)
	}
}

func TestExecPassingSuiteWithSeparateStderr(t *testing.T) {
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	var suite strings.Builder
	for i := 0; i < 160; i++ {
		fmt.Fprintf(&suite, "tests/test_pipeline_%03d.py::test_component PASSED\n", i)
	}
	suite.WriteString("=== 160 passed in 0.42s ===\n")
	for _, diagnostic := range []string{"", "warning: keep this diagnostic"} {
		var out, errOut bytes.Buffer
		args := []string{"--agent", "codex", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "call" + diagnostic, "--",
			"sh", "-c", `printf '%s' "$1"; printf '%s' "$2" >&2`, "sh", suite.String(), diagnostic}
		folded, err := ExecReport(args, &out, &errOut)
		if err != nil || errOut.String() != diagnostic || folded != (diagnostic == "") || (!folded && out.String() != suite.String()) {
			t.Fatalf("diagnostic=%q folded=%v stdout bytes=%d stderr=%q err=%v", diagnostic, folded, out.Len(), errOut.String(), err)
		}
	}
}

func TestExitErrorMessage(t *testing.T) {
	if got := (&ExitError{Code: 4}).Error(); got != "exit status 4" {
		t.Fatal(got)
	}
	if got := (&ExitError{Code: 4, Err: errors.New("boom")}).Error(); got != "boom" {
		t.Fatal(got)
	}
}

func exitCodeOf(t *testing.T, extra ...string) int {
	t.Helper()
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	args := append([]string{"--agent", "claude", "--session", "s", "--call-id", "c"}, extra...)
	_, err := ExecReport(args, &bytes.Buffer{}, &bytes.Buffer{})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("err = %v, want ExitError", err)
	}
	return ee.Code
}

func TestExecSignalKilledChildExitCode(t *testing.T) {
	if got := exitCodeOf(t, "--shell", "--", "kill -KILL $$"); got != 137 {
		t.Fatalf("code = %d, want 137", got)
	}
}

func TestExecMissingCommandExit127(t *testing.T) {
	if got := exitCodeOf(t, "--", "/nonexistent/binary-xyz"); got != 127 {
		t.Fatalf("code = %d, want 127", got)
	}
}

func TestExecForwardsStdin(t *testing.T) {
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	r, w, _ := os.Pipe()
	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old }()
	go func() { w.WriteString("piped-in"); w.Close() }()
	var out, errOut bytes.Buffer
	if err := Exec([]string{"--agent", "claude", "--session", "s", "--call-id", "c", "--mode", "observe", "--", "cat"}, &out, &errOut); err != nil || !strings.Contains(out.String(), "piped-in") {
		t.Fatalf("got (%q, %v)", out.String(), err)
	}
}

func TestExecForwardsSIGTERM(t *testing.T) {
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	done := make(chan error, 1)
	ready := filepath.Join(t.TempDir(), "ready")
	go func() {
		_, err := ExecReport([]string{"--agent", "claude", "--session", "s", "--call-id", "c", "--shell", "--", "touch " + ready + "; exec sleep 20"}, &bytes.Buffer{}, &bytes.Buffer{})
		done <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child never became ready")
		}
	}
	syscall.Kill(os.Getpid(), syscall.SIGTERM)
	select {
	case err := <-done:
		var ee *ExitError
		if !errors.As(err, &ee) || ee.Code != 143 {
			t.Fatalf("err = %v, want exit 143", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wrapper did not exit after SIGTERM")
	}
}

func TestShellPrefersSHELL(t *testing.T) {
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	marker := filepath.Join(dir, "marker")
	fake := filepath.Join(dir, "bash")
	script := "#!/bin/sh\necho \"$0 $*\" > " + marker + "\nexec /bin/sh \"$@\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"--agent", "claude", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "c1", "--mode", "observe", "--shell", "--", "echo hi"}
	run := func() string {
		var out, errOut bytes.Buffer
		if _, err := ExecReport(args, &out, &errOut); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	t.Setenv("SHELL", fake)
	if got := run(); strings.TrimSpace(got) != "hi" {
		t.Fatalf("out = %q", got)
	}
	if b, err := os.ReadFile(marker); err != nil || !strings.Contains(string(b), fake+" -c") {
		t.Fatalf("SHELL not used: marker %q err %v", b, err)
	}
	for _, bad := range []string{"relative/bash", "/nonexistent/bash", "/usr/bin/fish"} {
		t.Setenv("SHELL", bad)
		if got := shellPath(); got != "/bin/sh" {
			t.Fatalf("SHELL=%q -> %q, want /bin/sh", bad, got)
		}
		if got := run(); strings.TrimSpace(got) != "hi" {
			t.Fatalf("fallback failed: %q", got)
		}
	}
}

func TestExecObserveStreamsLive(t *testing.T) {
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	flag := filepath.Join(t.TempDir(), "seen")
	w := &flagWriter{path: flag}
	script := "echo first; i=0; while [ ! -f " + flag + " ] && [ $i -lt 100 ]; do sleep 0.05; i=$((i+1)); done; echo second"
	args := []string{"--agent", "claude", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "c1", "--mode", "observe", "--shell", "--", script}
	var errOut bytes.Buffer
	start := time.Now()
	if _, err := ExecReport(args, w, &errOut); err != nil {
		t.Fatal(err)
	}
	// Buffered output would leave the child waiting its full 5s timeout.
	if d := time.Since(start); d > 2*time.Second || w.buf.String() != "first\nsecond\n" {
		t.Fatalf("output not streamed live: %q after %v", w.buf.String(), d)
	}
}

// flagWriter creates path on first write, so the child only proceeds
// quickly if output reaches the writer while it is still running.
type flagWriter struct {
	path string
	buf  bytes.Buffer
}

func (w *flagWriter) Write(p []byte) (int, error) {
	if w.buf.Len() == 0 {
		_ = os.WriteFile(w.path, nil, 0o600)
	}
	return w.buf.Write(p)
}
