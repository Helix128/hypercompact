package fs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hypercompact/internal/domain/compact"
	domain "hypercompact/internal/domain/session"
)

const cargoProgress = "    Blocking waiting for file lock on build directory\n"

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

func TestReadOnlyRecoverCmdAndVerifyPersisted(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	s, id, err := CreateWithRecover(root, work, "api|compact|gpt-5.4", "hc-proxy show")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if s.HasTransformed() {
		t.Fatal("unexpected transformed state before projection")
	}
	original := strings.Repeat(cargoProgress, 100) + "warning: keep\n"
	view, err := s.Project("call_1", original)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view, "recover: hc-proxy show ") {
		t.Fatalf("expected hc-proxy show marker, got %q", view)
	}
	if !s.HasTransformed() {
		t.Fatal("expected HasTransformed to be true")
	}
	if err := s.VerifyPersisted(); err != nil {
		t.Fatalf("VerifyPersisted failed: %v", err)
	}

	ro, err := OpenReadOnly(root, work, id)
	if err != nil {
		t.Fatalf("OpenReadOnly while locked failed: %v", err)
	}
	defer ro.Close()
	var ref string
	for _, d := range s.data.Decisions {
		if d.ID != "" {
			ref = d.ID
		}
	}
	got, err := ro.Show(ref)
	if err != nil || got != original {
		t.Fatalf("read-only show mismatch: %v", err)
	}
	if err := ro.RecordCalls(map[string]string{"x": "y"}); err == nil {
		t.Fatal("read-only store allowed RecordCalls")
	}
	if _, err := ro.Project("x", original); err == nil {
		t.Fatal("read-only store allowed Project")
	}
	if err := ro.UpdateStats(func(v *Stats) { v.Attempts++ }); err == nil {
		t.Fatal("read-only store allowed UpdateStats")
	}

	sliced, err := compact.SliceLines(original, "1:2")
	if err != nil || sliced != cargoProgress+cargoProgress {
		t.Fatalf("SliceLines mismatch: %v %q", err, sliced)
	}
	if _, err := compact.SliceLines(original, "0:2"); err == nil {
		t.Fatal("expected invalid line range error")
	}

	if err := s.AdvanceHistory([]string{"m1", "m2"}, "", "pol"); err != nil {
		t.Fatal(err)
	}
	if err := s.RememberCompactedWindow([]string{"compacted_1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckHistory([]string{"compacted_1", "m3"}, "", "pol"); err != nil {
		t.Fatalf("expected compacted window prefix to be accepted: %v", err)
	}

	// Removing state.json on disk must fail VerifyPersisted.
	if err := os.Remove(filepath.Join(root, id, "state.json")); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyPersisted(); err == nil {
		t.Fatal("expected VerifyPersisted to fail when state.json is missing")
	}
	// Restore state.json so defer s.Close() succeeds cleanly.
	if err := s.save(s.data); err != nil {
		t.Fatal(err)
	}
}

func TestOpenOrCreateAndFindByRef(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	other := t.TempDir()
	sid := domain.SessionIDForKey("codex", work, "sess_1")
	if !identifier.MatchString(sid) || sid != domain.SessionIDForKey("codex", work, "sess_1") {
		t.Fatalf("expected deterministic 32-hex ID, got %q", sid)
	}

	s, err := OpenOrCreate(root, work, sid, "codex|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	orig := strings.Repeat(cargoProgress, 100) + "warning: hook_ref\n"
	view, err := s.Project("call_1", orig)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopening same deterministic ID works and preserves decisions.
	s2, err := OpenOrCreate(root, work, sid, "codex|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	gotView, err := s2.Project("call_1", orig)
	if err != nil || gotView != view {
		t.Fatalf("reopen mismatch: %v", err)
	}
	var ref string
	for _, d := range s2.data.Decisions {
		if d.ID != "" {
			ref = d.ID
		}
	}
	_ = s2.Close()

	foundOrig, foundSID, err := FindByRef(root, work, ref)
	if err != nil || foundSID != sid || foundOrig != orig {
		t.Fatalf("FindByRef failed: err=%v sid=%q", err, foundSID)
	}
	if _, _, err := FindByRef(root, other, ref); err == nil {
		t.Fatal("expected cross-workspace FindByRef to fail")
	}
	list, err := ListSessions(root, work)
	if err != nil || len(list) != 1 || list[0].ID != sid {
		t.Fatalf("unexpected ListSessions: %+v err=%v", list, err)
	}
}
