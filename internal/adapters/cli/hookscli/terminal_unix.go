//go:build !windows

package hookscli

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
)

func enableInstallTerminal(_ io.Writer) (func(), error) {
	state, err := sttySave()
	if err != nil {
		return nil, err
	}
	if err := sttyRaw(); err != nil {
		return nil, err
	}
	return func() { _ = sttyRestore(state) }, nil
}

func sttySave() (string, error) {
	var out bytes.Buffer
	cmd := exec.Command("stty", "-g")
	cmd.Stdin = os.Stdin
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func sttyRaw() error {
	cmd := exec.Command("stty", "-icanon", "-echo", "min", "1", "time", "0")
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func sttyRestore(state string) error {
	if state == "" {
		return nil
	}
	cmd := exec.Command("stty", state)
	cmd.Stdin = os.Stdin
	return cmd.Run()
}
