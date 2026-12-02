package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReplayRecoveryAndIsolation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	workspace := t.TempDir()
	s, id, err := Create(root, workspace, "compact:model")
	if err != nil {
		t.Fatal(err)
	}
	original := strings.Repeat(cargoProgress, 100) + "warning: preserve this\n"
	views, err := s.ProjectBatch(map[string]string{"one": original, "two": "small"})
	if err != nil {
		t.Fatal(err)
	}
	view := views["one"]
	if len(view) >= len(original) || !strings.Contains(view, "warning: preserve this") {
		t.Fatal("expected a lossless recoverable view")
	}
	var ref string
	for _, d := range s.data.Decisions {
		if d.ID != "" {
			ref = d.ID
		}
	}
	got, err := s.Show(ref)
	if err != nil || got != original {
		t.Fatal("recovery mismatch", err)
	}
	if _, err = Open(root, workspace, id, "compact:model"); err == nil {
		t.Fatal("simultaneous session opened")
	}
	if err = s.RecordCalls(map[string]string{"one": "Bash"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(root, t.TempDir(), id, ""); err == nil {
		t.Fatal("cross-workspace access")
	}
	s, err = Open(root, workspace, id, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Writer() != "compact:model" {
		t.Fatal("writer changed")
	}
	for _, input := range []string{original, view} {
		got, err = s.Project("one", input)
		if err != nil || got != view {
			t.Fatal("unstable replay", err)
		}
	}
	if _, err = s.Project("one", "different"); err != ErrDiverged {
		t.Fatal("divergence accepted", err)
	}
	if _, err = s.Project("two", "different"); err != ErrDiverged {
		t.Fatal("unchanged divergence accepted", err)
	}
	calls, err := s.KnownCalls()
	if err != nil || calls["one"] != "Bash" {
		t.Fatal("calls lost", err)
	}
}

func TestAtomicBatchAndRecognition(t *testing.T) {
	s, _, err := Create(filepath.Join(t.TempDir(), "store"), t.TempDir(), "writer")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Project("old", "first"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProjectBatch(map[string]string{"old": "changed", "new": strings.Repeat(cargoProgress, 100)}); err != ErrDiverged {
		t.Fatal("missing divergence", err)
	}
	if ok, _ := s.HasDecision("new"); ok {
		t.Fatal("partial batch persisted")
	}
	for i, input := range []string{strings.Repeat("warning: repeated\n", 400), strings.Repeat(strings.TrimSuffix(cargoProgress, "\n")+"\r\n", 100), strings.Repeat(cargoProgress, 3)} {
		out, err := s.Project(string(rune(65+i)), input)
		if err != nil || out != input {
			t.Fatal("unknown content changed", err)
		}
	}
}

func TestIntegrityAndExpiry(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	workspace := t.TempDir()
	s, id, err := Create(root, workspace, "writer")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Project("one", strings.Repeat(cargoProgress, 100))
	if err != nil {
		t.Fatal(err)
	}
	d := s.data.Decisions["one"]
	d.Original += "bad"
	s.data.Decisions["one"] = d
	if _, err = s.Show(d.ID); err == nil {
		t.Fatal("corruption accepted")
	}
	s.data.Expires = time.Now().Add(-time.Second)
	if err = s.save(s.data); err != nil {
		t.Fatal(err)
	}
	s.lock.Close()
	s.lock = nil
	if _, err = Open(root, workspace, id, "writer"); err == nil {
		t.Fatal("expired session opened")
	}
	if info, err := os.Stat(filepath.Join(root, id, "state.json")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("state permissions", err)
	}
}

func TestCleanupSkipsLockedAndRemovesExpired(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	s, id, err := Create(root, work, "writer")
	if err != nil {
		t.Fatal(err)
	}
	s.data.Expires = time.Now().Add(-time.Hour)
	if err := s.save(s.data); err != nil {
		t.Fatal(err)
	}
	cleanup(root)
	if _, err := os.Stat(filepath.Join(root, id)); err != nil {
		t.Fatal("active session removed", err)
	}
	s.lock.Close()
	s.lock = nil
	cleanup(root)
	if _, err := os.Stat(filepath.Join(root, id)); !os.IsNotExist(err) {
		t.Fatal("expired session retained", err)
	}
}
