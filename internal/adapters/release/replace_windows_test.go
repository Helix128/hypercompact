package release

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestRenameWaitsForAProgramThatIsOpenElsewhere(t *testing.T) {
	from := filepath.Join(t.TempDir(), "a.exe")
	to := from + ".old"
	if err := os.WriteFile(from, []byte("program"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(from)
	if err != nil {
		t.Fatal(err)
	}
	open, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		_ = windows.CloseHandle(open)
		t.Fatalf("the file is not held open: %v", err)
	}
	time.AfterFunc(400*time.Millisecond, func() { _ = windows.CloseHandle(open) })
	if err := Rename(from, to); err != nil {
		t.Fatal(err)
	}
}
