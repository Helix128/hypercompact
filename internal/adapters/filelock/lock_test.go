package filelock

import (
	"path/filepath"
	"testing"
)

func TestExclusiveLockUntilClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := Try(first); err != nil {
		t.Fatal(err)
	}
	second, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := Try(second); !Busy(err) {
		t.Fatalf("second lock was not excluded: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Try(second); err != nil {
		t.Fatalf("lock still held after close: %v", err)
	}
}
