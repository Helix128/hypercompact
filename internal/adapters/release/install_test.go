package release

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"hypercompact/internal/application/update"
)

// elfPayload carries the magic bytes validExecutable expects on this OS.
var elfPayload = func() string {
	if runtime.GOOS == "darwin" {
		return "\xcf\xfa\xed\xfenew-hypercomp"
	}
	return "\x7fELF\x02\x01\x01new-hypercomp"
}()

func TestInstallRejectsNonExecutablePayload(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hypercomp"), []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := Install(dir, update.Bundle{Binary: []byte("not an executable")}); err == nil {
		t.Fatal("expected error for text payload")
	}
	got, _ := os.ReadFile(filepath.Join(dir, "hypercomp"))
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
	for _, name := range []string{"hypercomp", "hc-hooks", "hc-proxy", "hc-claude"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old-"+name), 0755); err != nil {
			t.Fatal(err)
		}
	}

	err := Install(dir, update.Bundle{Binary: []byte(elfPayload)})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "hypercomp"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != elfPayload {
		t.Fatalf("got %q, want %q", string(got), elfPayload)
	}
	for _, legacy := range []string{"hc-hooks", "hc-proxy", "hc-claude"} {
		if _, err := os.Stat(filepath.Join(dir, legacy)); !os.IsNotExist(err) {
			t.Fatalf("expected legacy %s removed, err=%v", legacy, err)
		}
	}
}

func TestInstallAsReplacesRenamedBinaryOnly(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"hc", "hypercomp"} {
		os.WriteFile(filepath.Join(dir, n), []byte("old-"+n), 0755)
	}
	if err := InstallAs(dir, "hc", update.Bundle{Binary: []byte(elfPayload)}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "hc")); string(got) != elfPayload {
		t.Fatalf("hc = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "hypercomp")); string(got) != "old-hypercomp" {
		t.Fatalf("stray hypercomp modified: %q", got)
	}
}
