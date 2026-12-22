package fs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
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
	if err = s.saveMetadata(s.data); err != nil {
		t.Fatal(err)
	}
	s.lock.Close()
	s.lock = nil
	if _, err = Open(root, workspace, id, "writer"); err == nil {
		t.Fatal("expired session opened")
	}
	f, _, err := openPrivateFile(filepath.Join(root, id), "state.json")
	if err != nil {
		t.Fatal("state permissions", err)
	}
	f.Close()
}

func TestCleanupSkipsLockedAndRemovesExpired(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	s, id, err := Create(root, work, "writer")
	if err != nil {
		t.Fatal(err)
	}
	s.data.Expires = time.Now().Add(-time.Hour)
	if err := s.saveMetadata(s.data); err != nil {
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

func TestStatsAndCloseDoNotRewritePayload(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	s, id, err := Create(root, work, "writer")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s.lock != nil {
			_ = s.Close()
		}
	})

	original := strings.Repeat(cargoProgress, 100) + "warning: durable payload\n"
	view, err := s.Project("call", original)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCalls(map[string]string{"call": "Bash"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, id, "state.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateStats(func(v *Stats) { v.Attempts++ }); err != nil {
		t.Fatal(err)
	}
	afterStats, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, afterStats) {
		t.Fatalf("stats update rewrote payload: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	afterClose, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, afterClose) {
		t.Fatalf("close rewrote payload: %v", err)
	}

	reopened, err := Open(root, work, id, "writer")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := reopened.Stats().Attempts; got != 1 {
		t.Fatalf("stats did not survive reopen: attempts=%d", got)
	}
	if got, err := reopened.Show(s.data.Decisions["call"].ID); err != nil || got != original {
		t.Fatalf("recovery after reopen failed: %v", err)
	}
	if got, err := reopened.Project("call", original); err != nil || got != view {
		t.Fatalf("replay after reopen failed: %v", err)
	}
}

func TestLegacyV1StateFallback(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	s, id, err := Create(root, work, "legacy-writer")
	if err != nil {
		t.Fatal(err)
	}
	original := strings.Repeat(cargoProgress, 100) + "warning: legacy recovery\n"
	view, err := s.Project("legacy-call", original)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateStats(func(v *Stats) { v.Attempts = 3 }); err != nil {
		t.Fatal(err)
	}
	legacy := s.data
	legacy.Version = 1
	legacy.Generation = ""
	legacy.Expires = time.Now().Add(time.Hour)
	legacyBytes, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	legacyRef := legacy.Decisions["legacy-call"].ID
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, id)
	metaPath := filepath.Join(dir, "meta.json")
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var stale metadata
	if err := json.Unmarshal(metaBytes, &stale); err != nil {
		t.Fatal(err)
	}
	stale.Stats.Attempts = 99
	stale.Expires = time.Now().Add(2 * time.Hour)
	metaBytes, err = json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, metaBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), legacyBytes, 0600); err != nil {
		t.Fatal(err)
	}

	ro, err := OpenReadOnly(root, work, id)
	if err != nil {
		t.Fatalf("legacy read-only open failed: %v", err)
	}
	if got := ro.Stats().Attempts; got != 3 {
		t.Fatalf("legacy stats lost: attempts=%d", got)
	}
	if !ro.data.Expires.Equal(legacy.Expires) {
		t.Fatalf("legacy expiry came from stale metadata: got=%s want=%s", ro.data.Expires, legacy.Expires)
	}
	if got, err := ro.Show(legacyRef); err != nil || got != original {
		t.Fatalf("legacy recovery failed: %v", err)
	}
	_ = ro.Close()

	writable, err := Open(root, work, id, "legacy-writer")
	if err != nil {
		t.Fatalf("legacy writable open failed: %v", err)
	}
	defer writable.Close()
	if got, err := writable.Project("legacy-call", original); err != nil || got != view {
		t.Fatalf("legacy replay failed: %v", err)
	}
	if writable.data.Generation == "" || writable.data.Generation == stale.Generation {
		t.Fatalf("legacy migration did not replace stale generation: %q", writable.data.Generation)
	}
	migrated, err := loadStored(dir)
	if err != nil || migrated.legacy || migrated.data.Stats.Attempts != 3 || migrated.data.Generation != writable.data.Generation {
		t.Fatalf("legacy migration did not publish a consistent v2 session: %+v err=%v", migrated, err)
	}
}

func TestMismatchedMetadataGenerationRejected(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	s, id, err := Create(root, work, "writer")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s.lock != nil {
			_ = s.lock.Close()
		}
	}()
	if s.data.Generation == "" {
		t.Fatal("new state has no generation")
	}
	metaPath := filepath.Join(root, id, "meta.json")
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta metadata
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatal(err)
	}
	meta.Generation = domain.SessionIDForKey("different-generation")
	if meta.Generation == s.data.Generation {
		t.Fatal("test did not create a mismatched generation")
	}
	metaBytes, err = json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, metaBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyPersisted(); err == nil {
		t.Fatal("VerifyPersisted accepted mismatched generation")
	}
	if _, err := OpenReadOnly(root, work, id); err == nil {
		t.Fatal("read-only open accepted mismatched generation")
	}
	if err := s.lock.Close(); err != nil {
		t.Fatal(err)
	}
	s.lock = nil
	if _, err := Open(root, work, id, "writer"); err == nil {
		t.Fatal("writable open accepted mismatched generation")
	}
}

func TestMetadataFailureLeavesStatsAndPayloadUntouched(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	s, id, err := Create(root, t.TempDir(), "writer")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s.lock != nil {
			_ = s.lock.Close()
		}
	}()
	original := strings.Repeat(cargoProgress, 100)
	if _, err := s.Project("call", original); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, id, "state.json")
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	before := s.Stats()
	metaPath := filepath.Join(root, id, "meta.json")
	if err := os.Remove(metaPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(metaPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateStats(func(v *Stats) { v.Attempts++ }); err == nil {
		t.Fatal("expected metadata write failure")
	}
	if after := s.Stats(); after != before {
		t.Fatalf("failed stats update changed memory: before=%+v after=%+v", before, after)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(payload, got) {
		t.Fatalf("failed stats update changed payload: %v", err)
	}
}

func TestExpiredMetadataRecreatesDeterministicSession(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	id := domain.SessionIDForKey("test", work, "expired")
	s, err := OpenOrCreate(root, work, id, "writer", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	original := strings.Repeat(cargoProgress, 100) + "warning: old session\n"
	if _, err := s.Project("call", original); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCalls(map[string]string{"call": "Bash"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateStats(func(v *Stats) { v.Attempts = 4 }); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(root, id, "meta.json")
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta metadata
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatal(err)
	}
	meta.Expires = time.Now().Add(-time.Minute)
	metaBytes, err = json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, metaBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReadOnly(root, work, id); err == nil {
		t.Fatal("expired metadata opened read-only")
	}
	if _, err := Open(root, work, id, "writer"); err == nil {
		t.Fatal("expired metadata opened writable")
	}

	recreated, err := OpenOrCreate(root, work, id, "writer", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	defer recreated.Close()
	if got := recreated.Stats(); got != (Stats{}) {
		t.Fatalf("recreated session retained stats: %+v", got)
	}
	if ok, err := recreated.HasDecision("call"); err != nil || ok {
		t.Fatalf("recreated session retained payload decision: ok=%v err=%v", ok, err)
	}
	if calls, err := recreated.KnownCalls(); err != nil || len(calls) != 0 {
		t.Fatalf("recreated session retained calls: calls=%v err=%v", calls, err)
	}
}

func BenchmarkFindByRef(b *testing.B) {
	root := filepath.Join(b.TempDir(), "store")
	workspace := b.TempDir()
	original := strings.Repeat(cargoProgress, 2048) + "warning: keep exact\n"
	refs := make([]string, 24)
	for i := range refs {
		s, err := OpenOrCreate(root, workspace, fmt.Sprintf("%032x", i+1), "codex|compact", "hc-hooks show")
		if err != nil {
			b.Fatal(err)
		}
		if _, err := s.Project("call", original); err != nil {
			b.Fatal(err)
		}
		refs[i] = s.data.Decisions["call"].ID
		if err := s.Close(); err != nil {
			b.Fatal(err)
		}
	}
	for _, i := range []int{0, len(refs) - 1} {
		b.Run(fmt.Sprintf("session-%02d", i+1), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				got, sid, err := FindByRef(root, workspace, refs[i])
				if err != nil || got != original || sid != fmt.Sprintf("%032x", i+1) {
					b.Fatalf("wrong artifact: session=%s, err=%v", sid, err)
				}
			}
		})
	}
}

func TestVersionedProjectionReopensAndKeepsOriginal(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	workspace := t.TempDir()
	s, sid, err := Create(root, workspace, "codex|compact")
	if err != nil {
		t.Fatal(err)
	}
	original := strings.Repeat("src/generated/diagnostics/compiler_fixture.rs:10001:4: error[E0308]: expected u64, found u32\n", 100)
	cost := func(c compact.Candidate) (compact.Costs, bool) {
		switch c.Kind {
		case "literal":
			return compact.Costs{Text: compact.TokenCount{Tokens: 3600}}, true
		case compact.DiagnosticsColumnarV1:
			return compact.Costs{Text: compact.TokenCount{Tokens: 900}}, true
		}
		return compact.Costs{}, false
	}
	view, err := s.ProjectRouted("versioned", "auto", original, 1, cost)
	if err != nil || !strings.Contains(view, "File: src/generated/diagnostics/compiler_fixture.rs") {
		t.Fatalf("unexpected versioned view: %q, %v", view, err)
	}
	ref := s.data.Decisions["versioned"].ID
	if s.data.Decisions["versioned"].Kind != compact.DiagnosticsColumnarV1 {
		t.Fatalf("selected codec was not pinned: %q", s.data.Decisions["versioned"].Kind)
	}
	literal, err := s.ProjectRouted("literal", "auto", original, 3600, cost)
	if err != nil || literal != original || s.data.Decisions["literal"].ID != "" {
		t.Fatalf("unprofitable result did not stay literal: %v", err)
	}
	legacy, err := s.Project("legacy", strings.Repeat(cargoProgress, 150))
	if err != nil || !strings.Contains(legacy, "recover:") {
		t.Fatalf("expected legacy fold: %v", err)
	}
	if err := s.VerifyPersisted(); err != nil {
		t.Fatalf("verify persisted decisions: %v", err)
	}
	legacyRef := s.data.Decisions["legacy"].ID
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(root, workspace, sid, "codex|compact")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.ProjectRouted("literal", "auto", original, 1, cost); err != nil || got != original {
		t.Fatalf("persisted literal decision drifted: %v", err)
	}
	for _, input := range []string{original, view} {
		got, err := s.Project("versioned", input)
		if err != nil || got != view {
			t.Fatalf("replay drifted: %v", err)
		}
	}
	if got, err := s.Show(ref); err != nil || got != original {
		t.Fatalf("versioned recovery differs: %v", err)
	}
	if got, err := s.Show(legacyRef); err != nil || got != strings.Repeat(cargoProgress, 150) {
		t.Fatalf("legacy recovery differs: %v", err)
	}
	unknown, err := s.ProjectKind("unknown", "codec/v99/future", original)
	if err != nil || unknown != original || s.data.Decisions["unknown"].ID != "" {
		t.Fatalf("unknown codec must remain literal: %v", err)
	}
	tampered := s.data.Decisions["versioned"]
	tampered.Kind = "codec/v99/future"
	if domain.VerifyDecision(tampered, "hc-hooks show") || !domain.FutureKind(tampered, "hc-hooks show") {
		t.Fatal("unknown saved codec must stay recoverable by hash without trusting its view")
	}
	tampered.Original += "x"
	if domain.FutureKind(tampered, "hc-hooks show") {
		t.Fatal("hash mismatch passed verification")
	}
}

// writeSession fabricates a session dir with the given raw state.json and meta.json.
func writeSession(t *testing.T, root, id, state string, meta *metadata) string {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := makePrivateRoot(root); err != nil {
		t.Fatal(err)
	}
	if err := makePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	if meta != nil {
		b, _ := json.Marshal(meta)
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCleanupDecidesFromMetadataOnly(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	if err := makePrivateRoot(root); err != nil {
		t.Fatal(err)
	}
	// state.json is undecodable: cleanup must not need it when meta.json is valid.
	expired := writeSession(t, root, domain.SessionIDForKey("expired"), "not json", &metadata{Version: metadataVersion, Generation: domain.SessionIDForKey("g"), Expires: time.Now().Add(-time.Hour)})
	active := writeSession(t, root, domain.SessionIDForKey("active"), "not json", &metadata{Version: metadataVersion, Generation: domain.SessionIDForKey("g"), Expires: time.Now().Add(time.Hour)})
	cleanup(root)
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatal("expired session retained", err)
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatal("active session removed", err)
	}
}

func TestOpenOrCreateWaitsForBriefLockHolder(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	id := domain.SessionIDForKey("contended")
	first, err := OpenOrCreate(root, work, id, "writer", "")
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(300 * time.Millisecond); first.Close() }()
	second, err := OpenOrCreate(root, work, id, "writer", "")
	if err != nil {
		t.Fatalf("parallel open lost the session: %v", err)
	}
	second.Close()
}

func TestCorruptMetadataIsRecreatedAndCleanedUp(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	id := domain.SessionIDForKey("corrupt-meta")
	s, err := OpenOrCreate(root, work, id, "writer", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	meta := filepath.Join(root, id, "meta.json")
	if err := os.WriteFile(meta, []byte("{garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err = OpenOrCreate(root, work, id, "writer", "")
	if err != nil {
		t.Fatalf("corrupt meta.json made OpenOrCreate fail: %v", err)
	}
	s.Close()
	if _, err := readMetadata(filepath.Join(root, id)); err != nil {
		t.Fatal("metadata not recreated:", err)
	}

	// An abandoned session with corrupt meta ages out by mtime.
	old := domain.SessionIDForKey("corrupt-old")
	dir := writeSession(t, root, old, "{}", nil)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte("{garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * lifetime)
	if err := os.Chtimes(filepath.Join(dir, "meta.json"), past, past); err != nil {
		t.Fatal(err)
	}
	cleanup(root)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("corrupt abandoned session retained", err)
	}
}

func TestConcurrentWritersAndReader(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	id := domain.SessionIDForKey("concurrent")
	const writers, rounds = 8, 10
	if s, err := OpenOrCreate(root, work, id, "writer", ""); err != nil {
		t.Fatal(err)
	} else {
		s.Close()
	}
	done := make(chan struct{})
	var rd sync.WaitGroup
	rd.Add(1)
	go func() {
		defer rd.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			r, err := OpenReadOnly(root, work, id)
			if err != nil {
				t.Errorf("reader: %v", err)
				return
			}
			_ = r.Stats()
			r.Close()
		}
	}()
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				s, err := OpenOrCreate(root, work, id, "writer", "")
				if err != nil {
					t.Errorf("open: %v", err)
					return
				}
				if err := s.UpdateStats(func(st *Stats) { st.HookEligible++ }); err != nil {
					t.Errorf("update: %v", err)
				}
				s.Close()
			}
		}()
	}
	wg.Wait()
	close(done)
	rd.Wait()
	s, err := OpenReadOnly(root, work, id)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Stats().HookEligible; got != writers*rounds {
		t.Fatalf("lost stats: got %d want %d", got, writers*rounds)
	}
}

func TestUnreadableMetadataDoesNotResetSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX read permission bits")
	}
	if os.Geteuid() == 0 {
		t.Skip("chmod 000 does not block root")
	}
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	id := domain.SessionIDForKey("unreadable-meta")
	s, err := OpenOrCreate(root, work, id, "writer", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	dir := filepath.Join(root, id)
	meta, st := filepath.Join(dir, "meta.json"), filepath.Join(dir, "state.json")
	before, err := os.ReadFile(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(meta, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(meta, 0600)
	if s, err = OpenOrCreate(root, work, id, "writer", ""); err == nil {
		s.Close()
		t.Fatal("transient metadata read error did not fail OpenOrCreate")
	}
	after, rerr := os.ReadFile(st)
	if rerr != nil || !bytes.Equal(before, after) {
		t.Fatal("state.json modified after transient metadata error")
	}
	if _, err := os.Lstat(meta); err != nil {
		t.Fatal("meta.json removed after transient error:", err)
	}
}

func TestCorruptStateIsQuarantinedAndRecovered(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	work := t.TempDir()
	bad, good := domain.SessionIDForKey("bad-state"), domain.SessionIDForKey("good-state")
	s, err := OpenOrCreate(root, work, good, "writer", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = OpenOrCreate(root, work, bad, "writer", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	st := filepath.Join(root, bad, "state.json")
	if err := os.WriteFile(st, []byte("{garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err = OpenOrCreate(root, work, bad, "writer", "")
	if err != nil {
		t.Fatalf("corrupt state.json is sticky: %v", err)
	}
	s.Close()
	if b, err := os.ReadFile(st + ".corrupt"); err != nil || string(b) != "{garbage" {
		t.Fatal("corrupt state not quarantined", err)
	}
	g, err := Open(root, work, good, "writer")
	if err != nil {
		t.Fatalf("valid session lost: %v", err)
	}
	g.Close()
}

func TestTrailingGarbageStateRejected(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	s, id, err := Create(root, t.TempDir(), "writer")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	dir := filepath.Join(root, id)
	if _, err := loadStored(dir); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "state.json"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("\n{\"x\":1}")
	f.Close()
	if _, err := loadStored(dir); !errors.Is(err, errCorruptState) {
		t.Fatalf("trailing garbage accepted: %v", err)
	}
}

func TestStaleSessionTempsCleaned(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	s, id, err := Create(root, t.TempDir(), "writer")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	dir := filepath.Join(root, id)
	stale, fresh := filepath.Join(dir, ".session-old"), filepath.Join(dir, ".session-new")
	for _, p := range []string{stale, fresh} {
		if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * staleTemp)
	os.Chtimes(stale, past, past)
	// Held lock (active writer): nothing may be touched.
	lock, err := acquire(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	cleanup(root)
	if _, err := os.Stat(stale); err != nil {
		t.Fatal("temp removed under active writer lock")
	}
	lock.Close()
	cleanup(root)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale temp retained")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("fresh temp removed")
	}
}

func TestUpdateStatsNoChangeSkipsWrite(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	s, id, err := Create(root, t.TempDir(), "writer")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	meta := filepath.Join(root, id, "meta.json")
	before, _ := os.Stat(meta)
	if err := s.UpdateStats(func(*Stats) {}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(meta)
	if !os.SameFile(before, after) {
		t.Fatal("no-op UpdateStats rewrote meta.json")
	}
	if err := s.UpdateStats(func(v *Stats) { v.Attempts++ }); err != nil {
		t.Fatal(err)
	}
	after, _ = os.Stat(meta)
	if os.SameFile(before, after) {
		t.Fatal("changed stats not persisted")
	}
}

func TestWorkspaceKeyGitTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX executable fixture")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 30\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := gitTimeout
	gitTimeout = 200 * time.Millisecond
	defer func() { gitTimeout = old }()
	dir := t.TempDir()
	want, _ := canonical(dir)
	start := time.Now()
	got, err := workspaceKey(dir)
	if err != nil || got != want {
		t.Fatalf("got %q,%v want %q", got, err, want)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("git probe not bounded")
	}
}

func TestShellAgentSetIsBounded(t *testing.T) {
	s, _, err := CreateWithRecover(filepath.Join(t.TempDir(), "st"), t.TempDir(), "claude|compact", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := range maxShells + 1 {
		if err := s.RecordShell(strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordShell(strings.Repeat("a", maxAgentID+1)); err != nil {
		t.Fatal(err)
	}
	if len(s.data.Shells) != maxShells || s.HasShell("0") || !s.HasShell(strconv.Itoa(maxShells)) {
		t.Fatalf("unbounded shell set: %d", len(s.data.Shells))
	}
}
