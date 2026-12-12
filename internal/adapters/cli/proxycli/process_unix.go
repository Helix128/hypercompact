//go:build !windows

package proxycli

import (
	"os"
	"syscall"
)

var proxySignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGWINCH}

func runNative(bin string, args []string) error {
	return syscall.Exec(bin, append([]string{bin}, args...), os.Environ())
}

func terminateChild(child *os.Process) { _ = child.Signal(syscall.SIGTERM) }

func forwardProxySignal(child *os.Process, sig os.Signal) { _ = child.Signal(sig) }
