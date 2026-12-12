//go:build !windows

package fs

import (
	"errors"
	"os"
	"syscall"
	"time"
)

const lockWait = 2 * time.Second

func makePrivateRoot(path string) error { return os.MkdirAll(path, 0700) }
func makePrivateDir(path string) error  { return os.Mkdir(path, 0700) }
func samePath(a, b string) bool         { return a == b }

func privateDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm()&0077 != 0 {
		return errors.New("session directory is not private")
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return errors.New("session directory has wrong owner")
	}
	return nil
}

func openStateFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, errInvalidFile
	}
	return f, err
}

func checkPrivateFile(f *os.File) error {
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 {
		return errInvalidFile
	}
	return nil
}

func replaceState(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func removeExpiredSession(dir string, lock *os.File) {
	_ = os.RemoveAll(dir)
	_ = lock.Close()
}
