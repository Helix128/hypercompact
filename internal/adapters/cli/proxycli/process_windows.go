package proxycli

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

var proxySignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

func runNative(bin string, args []string) error {
	cmd := exec.Command(bin, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return &ExitError{Code: exitErr.ExitCode(), Err: err}
	}
	return err
}

func terminateChild(child *os.Process) { _ = child.Kill() }

func forwardProxySignal(child *os.Process, _ os.Signal) { terminateChild(child) }
