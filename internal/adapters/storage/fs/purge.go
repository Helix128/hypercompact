package fs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Purge deletes the sessions stored under root. It removes only the files a
// Store writes, from folders it can tell are its own, and never follows a link.
// left lists the session-named entries that are still there afterwards.
func Purge(root string) (left []string, err error) {
	p, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(p); err != nil || !samePath(resolved, p) || !info.IsDir() {
		return nil, fmt.Errorf("%s is a link or goes through one, so it was left alone; delete it yourself if you want it gone", p)
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, entry := range entries {
		if !identifier.MatchString(strings.TrimPrefix(entry.Name(), ".expired-")) {
			continue
		}
		dir := filepath.Join(p, entry.Name())
		if !entry.IsDir() || !storedSession(dir) {
			left = append(left, dir)
			continue
		}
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
		if os.Remove(dir) != nil { // other files or links remain
			left = append(left, dir)
		}
	}
	return left, errors.Join(errs...)
}

// storedSession reports whether dir is private, as a Store creates it, and holds
// metadata or state that a Store wrote. A name alone proves nothing.
func storedSession(dir string) bool {
	if privateDir(dir) != nil {
		return false
	}
	m, err := readMetadata(dir)
	hasMeta := err == nil && identifier.MatchString(m.Generation)
	if !hasMeta && !errors.Is(err, os.ErrNotExist) {
		return false
	}
	switch _, err = loadStored(dir); {
	case err == nil:
		return true
	case errors.Is(err, os.ErrNotExist), errors.Is(err, errCorruptMeta): // interrupted write
		return hasMeta
	default:
		return false
	}
}
