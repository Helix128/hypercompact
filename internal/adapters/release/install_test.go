package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"hypercompact/internal/application/update"
)

// testExecutable carries the magic bytes validExecutable expects on this OS.
var testExecutable = func() string {
	if runtime.GOOS == "windows" {
		return "MZnew-hypercomp"
	}
	if runtime.GOOS == "darwin" {
		return "\xcf\xfa\xed\xfenew-hypercomp"
	}
	return "\x7fELF\x02\x01\x01new-hypercomp"
}()

func TestInstallRejectsNonExecutablePayload(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ExecutableName()), []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := Install(dir, update.Bundle{Binary: []byte("not an executable")}); err == nil {
		t.Fatal("expected error for text payload")
	}
	got, _ := os.ReadFile(filepath.Join(dir, ExecutableName()))
	if string(got) != "old" {
		t.Fatalf("existing binary modified: %q", got)
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".hypercompact-update-*"))
	if len(left) != 0 {
		t.Fatalf("staging left behind: %v", left)
	}
}

func TestInstallReplacesBinaryAndCleansLegacyFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{ExecutableName(), "hc-hooks", "hc-proxy", "hc-claude"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old-"+name), 0755); err != nil {
			t.Fatal(err)
		}
	}

	err := Install(dir, update.Bundle{Binary: []byte(testExecutable)})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, ExecutableName()))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != testExecutable {
		t.Fatalf("got %q, want %q", string(got), testExecutable)
	}
	for _, legacy := range []string{"hc-hooks", "hc-proxy", "hc-claude"} {
		if _, err := os.Stat(filepath.Join(dir, legacy)); !os.IsNotExist(err) {
			t.Fatalf("expected legacy %s removed, err=%v", legacy, err)
		}
	}
}

func TestInstallAsReplacesRenamedBinaryOnly(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"hc", ExecutableName()} {
		os.WriteFile(filepath.Join(dir, n), []byte("old-"+n), 0755)
	}
	if err := InstallAs(dir, "hc", update.Bundle{Binary: []byte(testExecutable)}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "hc")); string(got) != testExecutable {
		t.Fatalf("hc = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, ExecutableName())); string(got) != "old-"+ExecutableName() {
		t.Fatalf("stray hypercomp modified: %q", got)
	}
}

func TestReplaceRunningImage(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("HYPERCOMPACT_TEST_REPLACE_RUNNING_IMAGE") == "1" {
		if err := InstallAs(filepath.Dir(exe), filepath.Base(exe), update.Bundle{Binary: []byte(testExecutable)}); err != nil {
			t.Fatal(err)
		}
		return
	}

	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	copyExe := filepath.Join(dir, ExecutableName())
	if err := os.WriteFile(copyExe, binary, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(copyExe, "-test.run=^TestReplaceRunningImage$")
	cmd.Env = append(os.Environ(), "HYPERCOMPACT_TEST_REPLACE_RUNNING_IMAGE=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("self-update failed: %v\n%s", err, output)
	}
	if got, err := os.ReadFile(copyExe); err != nil || string(got) != testExecutable {
		t.Fatalf("running executable was not replaced: %v", err)
	}
	// The next update must also work after the original process exits.
	if err := Install(dir, update.Bundle{Binary: []byte(testExecutable)}); err != nil {
		t.Fatal(err)
	}
}
