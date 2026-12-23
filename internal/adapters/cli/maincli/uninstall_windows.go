package maincli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"

	"hypercompact/internal/adapters/release"
)

func removeBinaries(self string) error {
	dir := filepath.Dir(self)
	if err := removeWindowsExecutable(self); err != nil {
		return err
	}
	for _, name := range []string{"hc-hooks", "hc-proxy", "hc-claude", "hc-hooks.exe", "hc-proxy.exe", "hc-claude.exe"} {
		_ = os.Remove(filepath.Join(dir, name))
	}
	_ = os.Remove(filepath.Join(dir, "."+filepath.Base(self)+".hypercompact-old.exe"))
	return nil
}

func removeWindowsExecutable(self string) error {
	if err := os.Remove(self); err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	stage, err := os.MkdirTemp(filepath.Dir(self), ".hypercompact-uninstall-")
	if err != nil {
		return err
	}
	staged := filepath.Join(stage, filepath.Base(self))
	if err := release.Rename(self, staged); err != nil {
		_ = os.Remove(stage)
		return err
	}

	powerShell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(powerShell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
		"Wait-Process -Id ([int]$env:HC_UNINSTALL_PID) -Timeout 30 -ErrorAction SilentlyContinue; for ($i = 0; $i -lt 50; $i++) { Remove-Item -LiteralPath $env:HC_UNINSTALL_IMAGE -Force -ErrorAction SilentlyContinue; if (!(Test-Path -LiteralPath $env:HC_UNINSTALL_IMAGE)) { break }; Start-Sleep -Milliseconds 200 }; Remove-Item -LiteralPath $env:HC_UNINSTALL_STAGE -Force -ErrorAction SilentlyContinue")
	cmd.Env = append(os.Environ(), "HC_UNINSTALL_PID="+strconv.Itoa(os.Getpid()), "HC_UNINSTALL_STAGE="+stage, "HC_UNINSTALL_IMAGE="+staged)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not remove %s automatically: %w", stage, err)
	}
	return cmd.Process.Release()
}
