package hookenv

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hypercompact/internal/adapters/protocol/strictjson"
)

func TestReadBounded(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr error
	}{
		{"small", "hello", nil},
		{"at limit", strings.Repeat("a", strictjson.MaxBytes), nil},
		{"over limit", strings.Repeat("a", strictjson.MaxBytes+1), io.ErrShortBuffer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ReadBounded(strings.NewReader(tt.in))
			if err != tt.wantErr {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err == nil && !bytes.Equal(got, []byte(tt.in)) {
				t.Fatalf("content mismatch")
			}
		})
	}
}

func TestStateRoot(t *testing.T) {
	abs := t.TempDir()
	tests := []struct {
		name, hc, xdg, want string
		wantErr             bool
	}{
		{"override", abs, "", abs, false},
		{"xdg", "", abs, filepath.Join(abs, "hypercompact", "hooks"), false},
		{"relative override", "rel/dir", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HC_HOOKS_STATE_DIR", tt.hc)
			t.Setenv("XDG_STATE_HOME", tt.xdg)
			got, err := StateRoot()
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("got (%q, %v), want (%q, err=%v)", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestStateRootHomeFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HC_HOOKS_STATE_DIR", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", "")
	got, err := StateRoot()
	want := filepath.Join(home, ".local", "state", "hypercompact", "hooks")
	if runtime.GOOS == "windows" {
		want = filepath.Join(home, "AppData", "Local", "hypercompact", "hooks")
	}
	if err != nil || got != want {
		t.Fatalf("got (%q, %v), want %q", got, err, want)
	}
}

func TestStateRootForAgent(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HC_HOOKS_STATE_DIR", root)
	tests := []struct {
		agent   string
		want    string
		wantErr bool
	}{
		{"claude", filepath.Join(root, "claude"), false},
		{"codex", filepath.Join(root, "codex"), false},
		{"bogus", "", true},
		{"", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.agent, func(t *testing.T) {
			got, err := StateRootForAgent(tt.agent)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("got (%q, %v), want (%q, err=%v)", got, err, tt.want, tt.wantErr)
			}
		})
	}
	t.Run("propagates root error", func(t *testing.T) {
		t.Setenv("HC_HOOKS_STATE_DIR", "relative")
		if _, err := StateRootForAgent("claude"); err == nil {
			t.Fatal("want error")
		}
	})
}

func TestCanonAbsDir(t *testing.T) {
	dir := t.TempDir()
	real, _ := filepath.EvalSymlinks(dir)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	missing := filepath.Join(dir, "nope", "..", "gone")
	tests := []struct {
		name, in, want string
		ok             bool
	}{
		{"plain", dir, real, true},
		{"symlink", link, real, true},
		{"missing cleaned", missing, filepath.Join(dir, "gone"), true},
		{"relative rejected", "a/b", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := CanonAbsDir(tt.in)
			if ok != tt.ok || got != tt.want {
				t.Fatalf("got (%q, %v), want (%q, %v)", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestSameCwd(t *testing.T) {
	t.Chdir(t.TempDir())
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(wd, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	tests := []struct {
		name, in string
		want     bool
	}{
		{"same", wd, true},
		{"symlink", link, true},
		{"empty", "", false},
		{"different", t.TempDir(), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SameCwd(tt.in); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

const id = "0123456789abcdef0123456789abcdef"

func TestOpenSession(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	cwd := t.TempDir()
	t.Run("create succeeds", func(t *testing.T) {
		h, err := OpenSession(root, cwd, id, "claude|compact", true)()
		if err != nil || h == nil {
			t.Fatalf("got (%v, %v)", h, err)
		}
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("open missing session fails", func(t *testing.T) {
		empty := filepath.Join(t.TempDir(), "state")
		h, err := OpenSession(empty, cwd, id, "w", true)()
		if err != nil {
			t.Fatal(err)
		}
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		_, err = OpenSession(empty, cwd, "abcdefabcdefabcdefabcdefabcdefab", "w", false)()
		if err == nil || !strings.Contains(err.Error(), "session unavailable") {
			t.Fatalf("want missing-session error, got %v", err)
		}
		t.Logf("err = %v", err)
	})
	t.Run("create under file root fails", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenSession(f, cwd, id, "w", true)(); err == nil {
			t.Fatal("want error")
		}
	})
}
