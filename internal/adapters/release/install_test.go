package release

import (
	"os"
	"path/filepath"
	"testing"

	"hypercompact/internal/application/update"
)

func TestInstallReplacesBinaryAndCleansLegacyFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"hypercomp", "hc-hooks", "hc-proxy", "hc-claude"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old-"+name), 0755); err != nil {
			t.Fatal(err)
		}
	}

	err := Install(dir, update.Bundle{Binary: []byte("new-hypercomp")})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "hypercomp"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new-hypercomp" {
		t.Fatalf("got %q, want %q", string(got), "new-hypercomp")
	}
	for _, legacy := range []string{"hc-hooks", "hc-proxy", "hc-claude"} {
		if _, err := os.Stat(filepath.Join(dir, legacy)); !os.IsNotExist(err) {
			t.Fatalf("expected legacy %s removed, err=%v", legacy, err)
		}
	}
}
