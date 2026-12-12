package release

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"hypercompact/internal/adapters/filelock"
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

func ExecutableName() string {
	if runtime.GOOS == "windows" {
		return "hypercomp.exe"
	}
	return "hypercomp"
}

// Install replaces the platform executable in dir.
func Install(dir string, bundle update.Bundle) error { return InstallAs(dir, ExecutableName(), bundle) }

// InstallAs replaces dir/name, so a renamed binary updates itself.
func InstallAs(dir, name string, bundle update.Bundle) error {
	if !validExecutable(bundle.Binary) {
		return errors.New("downloaded payload is not a valid executable for this platform")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	lock, err := filelock.Open(filepath.Join(dir, ".hypercompact-update.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := filelock.Try(lock); err != nil {
		return fmt.Errorf("lock installation directory: %w", err)
	}

	stage, err := os.MkdirTemp(dir, ".hypercompact-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	staged := filepath.Join(stage, name)
	if err := writeSynced(staged, bundle.Binary); err != nil {
		return err
	}
	dst := filepath.Join(dir, name)
	if info, err := os.Lstat(dst); err == nil {
		if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("cannot replace %s: expected a file or symbolic link", dst)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := replaceExecutable(staged, dst); err != nil {
		return err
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
