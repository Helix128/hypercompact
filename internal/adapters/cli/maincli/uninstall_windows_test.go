package maincli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRemoveRunningWindowsExecutable(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("HYPERCOMPACT_TEST_UNINSTALL_IMAGE") == "1" {
		if err := removeWindowsExecutable(self); err != nil {
			t.Fatal(err)
		}
		return
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "hypercomp.exe")
	if err := os.WriteFile(target, body, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), target, "-test.run=^TestRemoveRunningWindowsExecutable$")
	cmd.Env = append(os.Environ(), "HYPERCOMPACT_TEST_UNINSTALL_IMAGE=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("uninstall failed: %v\n%s", err, output)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("original executable remains: %v", err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the uninstall helper did not remove the staged executable")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
