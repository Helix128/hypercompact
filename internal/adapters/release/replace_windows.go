package release

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

// Rename renames a program. An antivirus often has a new program open for a
// moment, so a file in use is tried again for up to three seconds.
func Rename(from, to string) error {
	for start := time.Now(); ; time.Sleep(50 * time.Millisecond) {
		err := os.Rename(from, to)
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || time.Since(start) > 3*time.Second {
			return err
		}
	}
}

func replaceExecutable(staged, dst string) error {
	backup := filepath.Join(filepath.Dir(dst), "."+filepath.Base(dst)+".hypercompact-old.exe")
	// Windows can rename a running image to a fresh filename on the same
	// volume, but cannot replace or remove that image while it is mapped.
	// A later update removes the backup after the old process has exited.
	_, err := os.Lstat(dst)
	if errors.Is(err, os.ErrNotExist) {
		if err := Rename(staged, dst); err != nil {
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
	if err := Rename(dst, backup); err != nil {
		return err
	}
	if err := Rename(staged, dst); err != nil {
		if restoreErr := Rename(backup, dst); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("restore failed, original executable at %s: %w", backup, restoreErr))
		}
		return err
	}
	_ = os.Remove(backup)
	return nil
}
