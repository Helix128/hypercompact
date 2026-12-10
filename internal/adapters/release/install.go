package release

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"hypercompact/internal/application/update"
)

// validExecutable checks the executable magic number for the running platform.
func validExecutable(b []byte) bool {
	switch runtime.GOOS {
	case "linux", "freebsd", "netbsd", "openbsd", "illumos", "solaris":
		return bytes.HasPrefix(b, []byte("\x7fELF"))
	case "darwin":
		for _, m := range []string{"\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe"} {
			if bytes.HasPrefix(b, []byte(m)) {
				return true
			}
		}
		return false
	case "windows":
		return bytes.HasPrefix(b, []byte("MZ"))
	}
	return true
}

// Install replaces dir/hypercomp.
func Install(dir string, bundle update.Bundle) error { return InstallAs(dir, "hypercomp", bundle) }

// InstallAs replaces dir/name, so a renamed binary updates itself.
func InstallAs(dir, name string, bundle update.Bundle) error {
	if !validExecutable(bundle.Binary) {
		return errors.New("downloaded payload is not a valid executable for this platform")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".hypercompact-update.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("lock installation directory: %w", err)
	}

	stage, err := os.MkdirTemp(dir, ".hypercompact-update-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stage)
		}
	}()

	files := []struct {
		name     string
		contents []byte
		existed  bool
	}{
		{name: name, contents: bundle.Binary},
	}
	for i := range files {
		file := &files[i]
		staged := filepath.Join(stage, file.name)
		if err := writeSynced(staged, file.contents); err != nil {
			return err
		}
		if err := os.Chmod(staged, 0755); err != nil {
			return err
		}
		dest := filepath.Join(dir, file.name)
		info, err := os.Lstat(dest)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("cannot replace %s: expected a file or symbolic link", dest)
		}
		backup := filepath.Join(stage, file.name+".old")
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(dest)
			if err != nil {
				return err
			}
			err = os.Symlink(target, backup)
			if err != nil {
				return err
			}
		} else if err := os.Link(dest, backup); err != nil {
			return err
		}
		file.existed = true
	}

	for i, file := range files {
		dest := filepath.Join(dir, file.name)
		if err := os.Rename(filepath.Join(stage, file.name), dest); err != nil {
			for _, replaced := range files[:i] {
				dest := filepath.Join(dir, replaced.name)
				var rollbackErr error
				if replaced.existed {
					rollbackErr = os.Rename(filepath.Join(stage, replaced.name+".old"), dest)
				} else {
					rollbackErr = os.Remove(dest)
				}
				if rollbackErr != nil {
					cleanup = false
					err = errors.Join(err, fmt.Errorf("rollback failed for %s; recovery files in %s: %w", dest, stage, rollbackErr))
				}
			}
			return err
		}
	}
	// Best-effort cleanup of legacy multi-binary leftovers after successful swap.
	for _, legacy := range []string{"hc-hooks", "hc-proxy", "hc-claude"} {
		if legacy == name {
			continue
		}
		_ = os.Remove(filepath.Join(dir, legacy))
	}
	return nil
}

func writeSynced(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
