package hookscli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSelfTargetResolvesSymlinkAndRename(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real", "hc-renamed")
	os.MkdirAll(filepath.Dir(real), 0755)
	os.WriteFile(real, []byte("x"), 0755)
	link := filepath.Join(root, "bin-link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	dir, name, err := selfTarget(func() (string, error) { return link, nil })
	want, _ := filepath.EvalSymlinks(filepath.Dir(real))
	if err != nil || dir != want || name != "hc-renamed" {
		t.Fatalf("got (%q, %q, %v)", dir, name, err)
	}
}
