//go:build !windows

package fs

import (
	"os"
	"testing"
)

func makeStatePublic(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
}
