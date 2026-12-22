package fs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Purge deletes the sessions stored under root. It removes only the files a
// Store writes, leaves everything else in place and never follows a link.
func Purge(root string) error {
	p, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(p); err != nil || !samePath(resolved, p) || !info.IsDir() {
		return fmt.Errorf("%s is a link or goes through one, so it was left alone", p)
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		if !entry.IsDir() || !identifier.MatchString(strings.TrimPrefix(entry.Name(), ".expired-")) {
			continue
		}
		dir := filepath.Join(p, entry.Name())
		files, err := os.ReadDir(dir)
		errs = append(errs, err)
		for _, f := range files {
			switch name := f.Name(); {
			case !f.Type().IsRegular():
			case name == "lock", name == "meta.json", name == "state.json", name == "state.json.corrupt",
				name == ".retired", strings.HasPrefix(name, ".session-"):
				errs = append(errs, os.Remove(filepath.Join(dir, name)))
			}
		}
		_ = os.Remove(dir) // fails, keeping the folder, when other files remain
	}
	return errors.Join(errs...)
}
