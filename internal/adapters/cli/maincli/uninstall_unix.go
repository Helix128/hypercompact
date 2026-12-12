//go:build !windows

package maincli

import (
	"os"
	"path/filepath"
)

func removeBinaries(self string) error {
	for _, name := range []string{"hypercomp", "hc-hooks", "hc-proxy", "hc-claude"} {
		_ = os.Remove(filepath.Join(filepath.Dir(self), name))
	}
	return nil
}
