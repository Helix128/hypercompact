package runner

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsExec(t *testing.T) {
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--agent", "agy", "--session", "windows", "--call-id", "child", "--mode", "observe"}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(write, "child input"); err != nil {
		t.Fatal(err)
	}
	_ = write.Close()
	old := os.Stdin
	os.Stdin = read
	defer func() { os.Stdin = old; _ = read.Close() }()
	var out, stderr bytes.Buffer
	execArgs := append(append([]string{}, args...), "--", self, "-test.run=^TestWindowsExecChild$", "--", "a path with spaces", `embedded"quote`)
	err = Exec(execArgs, &out, &stderr)
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 7 || out.String() != `a path with spaces|embedded"quote|child input` {
		t.Fatalf("direct command = (%q, %q, %v)", &out, &stderr, err)
	}
	out.Reset()
	stderr.Reset()
	err = Exec(append(args, "--merge-stderr", "--shell", "--", `echo hi & echo error 1>&2 & exit /b 3`), &out, &stderr)
	if !errors.As(err, &exitErr) || exitErr.Code != 3 || !strings.Contains(out.String(), "hi") || !strings.Contains(out.String(), "error") || stderr.Len() != 0 {
		t.Fatalf("shell command = (%q, %q, %v)", &out, &stderr, err)
	}
	out.Reset()
	stderr.Reset()
	err = Exec(append(args, "--", filepath.Join(t.TempDir(), "no-such.exe")), &out, &stderr)
	if !errors.As(err, &exitErr) || exitErr.Code != 127 {
		t.Fatalf("missing command: %v", err)
	}
}

func TestWindowsExecChild(t *testing.T) {
	if len(os.Args) != 5 || os.Args[2] != "--" {
		return
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(9)
	}
	_, _ = io.WriteString(os.Stdout, strings.Join(os.Args[3:], "|")+"|"+string(data))
	os.Exit(7)
}

func TestPowerShellKeepsItsOwnModulesUnderPowerShell7(t *testing.T) {
	modules := filepath.Join(os.Getenv("ProgramFiles"), "PowerShell", "7", "Modules")
	if _, err := os.Stat(modules); err != nil {
		t.Skip("PowerShell 7 is not installed")
	}
	t.Setenv("PSModulePath", modules)
	hash := "(Get-FileHash -LiteralPath $PSHOME\\powershell.exe).Algorithm; $env:PSModulePath"
	out, err := powerShellCommand(hash).Output()
	if err != nil || !strings.HasPrefix(string(out), "SHA256") || !strings.Contains(string(out), modules) {
		t.Fatalf("Get-FileHash under PowerShell 7: %v\n%s", err, out)
	}
	// A PowerShell 7 that the command starts must still load its own modules.
	t.Setenv("HC_TEST_PWSH", filepath.Join(filepath.Dir(modules), "pwsh.exe"))
	nested := `& $env:HC_TEST_PWSH -NoProfile -NonInteractive -Command '(Get-FileHash -LiteralPath $PSHOME\pwsh.exe).Algorithm; $null = Get-ChildItem $PSHOME; Get-Module Microsoft.PowerShell.Utility, Microsoft.PowerShell.Management | ForEach-Object ModuleBase'`
	out, err = powerShellCommand(nested).Output()
	if err != nil || !strings.HasPrefix(string(out), "SHA256") || !strings.Contains(string(out), "PowerShell\\7") || strings.Contains(strings.ToLower(string(out)), "system32") {
		t.Fatalf("PowerShell 7 started by the command: %v\n%s", err, out)
	}
}
