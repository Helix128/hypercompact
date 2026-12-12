package runner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const shellHelp = "execute via PowerShell (codex), Git Bash (claude), or cmd.exe (agy)"

var childSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

func forwardSignal(child *os.Process, _ os.Signal) {
	// Go cannot send os.Interrupt to an arbitrary Windows process.
	_ = child.Kill()
}

func childExitCode(err *exec.ExitError) int { return err.ExitCode() }

func shellCommand(agent, script string) (*exec.Cmd, error) {
	switch agent {
	case "codex":
		return powerShellCommand(script), nil
	case "claude":
		if bash := os.Getenv("CLAUDE_CODE_GIT_BASH_PATH"); filepath.IsAbs(bash) {
			return exec.Command(bash, "-c", script), nil
		}
		// Git Bash can be installed without adding bash.exe to PATH.
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if dir := os.Getenv(env); dir != "" {
				bash := filepath.Join(dir, "Git", "bin", "bash.exe")
				if info, err := os.Stat(bash); err == nil && info.Mode().IsRegular() {
					return exec.Command(bash, "-c", script), nil
				}
			}
		}
		if bash, err := exec.LookPath("bash.exe"); err == nil {
			return exec.Command(bash, "-c", script), nil
		}
		return nil, errors.New("Git Bash is required for Claude Bash commands (set CLAUDE_CODE_GIT_BASH_PATH)")
	}
	shell := os.Getenv("ComSpec")
	if !filepath.IsAbs(shell) {
		shell = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	}
	cmd := exec.Command(shell)
	// cmd.exe has its own parsing rules. Supply the shell input verbatim and
	// use /s to have cmd remove the outer quotes before interpreting it.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: syscall.EscapeArg(shell) + ` /d /s /c "` + script + `"`}
	return cmd, nil
}
