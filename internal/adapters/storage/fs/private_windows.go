package fs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const lockWait = 10 * time.Second

func makePrivateRoot(path string) error {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return err
	}
	if !samePath(resolved, parent) {
		return fmt.Errorf("symlink in session root: %q resolved to %q", parent, resolved)
	}
	if err := makePrivateDir(path); !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

func makePrivateDir(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sid := user.User.Sid.String()
	// Protect the directory from its parent's DACL and let its children inherit
	// only the current user's, SYSTEM's and administrators' access.
	sd, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;OICI;FA;;;" + sid + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attr := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	if err := windows.CreateDirectory(name, &attr); err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	return nil
}

func samePath(a, b string) bool {
	expand := func(p string) string {
		name, err := windows.UTF16PtrFromString(p)
		if err != nil {
			return filepath.Clean(p)
		}
		n, err := windows.GetLongPathName(name, nil, 0)
		if err != nil || n == 0 {
			return filepath.Clean(p)
		}
		buf := make([]uint16, n+1)
		n, err = windows.GetLongPathName(name, &buf[0], uint32(len(buf)))
		if err != nil || n == 0 || int(n) >= len(buf) {
			return filepath.Clean(p)
		}
		return filepath.Clean(windows.UTF16ToString(buf[:n]))
	}
	return strings.EqualFold(expand(a), expand(b))
}

func privateDir(path string) error {
	f, err := openStateFile(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.IsDir() {
		return errors.New("invalid session directory")
	}
	return checkACL(f)
}

func openStateFile(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		windows.CloseHandle(h)
		return nil, errInvalidFile
	}
	return os.NewFile(uintptr(h), path), nil
}

func checkPrivateFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errInvalidFile
	}
	return checkACL(f)
}

func checkACL(f *os.File) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !trustedSID(owner, user.User.Sid) {
		return errInvalidFile
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return errInvalidFile
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			continue
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if trustedSID(sid, user.User.Sid) {
				continue
			}
		}
		return errInvalidFile
	}
	return nil
}

func trustedSID(sid, user *windows.SID) bool {
	return sid.Equals(user) || sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid)
}

func replaceState(oldPath, newPath string) error {
	oldName, err := windows.UTF16PtrFromString(oldPath)
	if err != nil {
		return err
	}
	newName, err := windows.UTF16PtrFromString(newPath)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		err := windows.MoveFileEx(oldName, newName, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
		if err == nil || attempt == 20 || (!errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION)) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// File contents are flushed before the write-through rename. Windows does not
// support FlushFileBuffers on directory handles.
func syncDir(string) error { return nil }

func removeExpiredSession(dir string, lock *os.File) {
	defer lock.Close()
	id, err := randomID()
	if err != nil {
		return
	}
	// Mark while holding the lock so a waiter cannot reopen retired state.
	marker := filepath.Join(dir, ".retired")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		return
	}
	if err := lock.Close(); err != nil {
		return
	}
	retired := filepath.Join(filepath.Dir(dir), ".expired-"+id)
	if err := os.Rename(dir, retired); err != nil {
		return
	}
	_ = os.RemoveAll(retired)
}
