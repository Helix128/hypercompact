package release

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func replaceExecutable(staged, dst string) error {
	backup := filepath.Join(filepath.Dir(dst), "."+filepath.Base(dst)+".hypercompact-old.exe")
	// Windows can rename a running image to a fresh filename on the same
	// volume, but cannot replace or remove that image while it is mapped.
	// A later update removes the backup after the old process has exited.
	_, err := os.Lstat(dst)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(staged, dst); err != nil {
			return err
		}
		_ = os.Remove(backup)
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.Remove(backup); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove previous update backup: %w", err)
	}
	if err := os.Rename(dst, backup); err != nil {
		return err
	}
	if err := os.Rename(staged, dst); err != nil {
		if restoreErr := os.Rename(backup, dst); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("restore failed, original executable at %s: %w", backup, restoreErr))
		}
		return err
	}
	_ = os.Remove(backup)
	return nil
}
