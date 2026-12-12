//go:build !windows

package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const shellHelp = "execute command via $SHELL -c (POSIX-style shells only), else /bin/sh -c"

var childSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

func forwardSignal(child *os.Process, sig os.Signal) {
	_ = child.Signal(sig)
}

func childExitCode(err *exec.ExitError) int {
	if ws, ok := err.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return err.ExitCode()
}

func shellCommand(_ string, script string) (*exec.Cmd, error) {
	return exec.Command(shellPath(), "-c", script), nil
}

// shellPath returns $SHELL when it is an absolute, executable POSIX-style
// shell (so -c semantics match sh), else /bin/sh.
func shellPath() string {
	sh := os.Getenv("SHELL")
	if !filepath.IsAbs(sh) {
		return "/bin/sh"
	}
	switch filepath.Base(sh) {
	case "sh", "bash", "dash", "zsh", "ksh", "mksh", "ash":
	default:
		return "/bin/sh"
	}
	if st, err := os.Stat(sh); err != nil || st.IsDir() || st.Mode().Perm()&0o111 == 0 {
		return "/bin/sh"
	}
	return sh
}
