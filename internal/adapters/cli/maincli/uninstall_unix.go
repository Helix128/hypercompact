//go:build !windows

package maincli

import (
	"errors"
	"os"
	"path/filepath"
)

func removeBinaries(self string) error {
	for _, name := range []string{"hypercomp", "hc-hooks", "hc-proxy", "hc-claude"} {
		if err := os.Remove(filepath.Join(filepath.Dir(self), name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
