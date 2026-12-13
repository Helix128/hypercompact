package fs

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	domain "hypercompact/internal/domain/session"
)

// project stores originals under fixed recovery IDs so prefix collisions are deterministic.
func project(t *testing.T, s *Store, ids map[string]string) {
	t.Helper()
	d := s.data
	for call, rid := range ids {
		original := strings.Repeat(cargoProgress, 100) + "warning: " + call + "\n"
		next := func() (string, error) { return rid, nil }
		if _, _, err := domain.Project(&d, map[string]string{call: original}, "", s.recoverCmd(), next, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.save(d); err != nil {
		t.Fatal(err)
	}
	s.data = d
}

func TestShortRefsPrefixLookupAndLegacyIDs(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	workspace := t.TempDir()
	s, err := OpenOrCreate(root, workspace, strings.Repeat("a", 32), "claude|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	s.UseShortRefs()
	view, err := s.ProjectAuto("minted", strings.Repeat(cargoProgress, 100))
	if err != nil {
		t.Fatal(err)
	}
	if id := s.data.Decisions["minted"].ID; len(id) != ShortRefLen || !strings.Contains(view, "hc-hooks show "+id+"]") {
		t.Fatalf("want a %d-hex marker ID, got %q in %q", ShortRefLen, id, view)
	}

	legacy := "0123456789abcdef0123456789abcdef"
	project(t, s, map[string]string{"one": "abcdabcd1111", "two": "abcdabcd2222", "old": legacy})
	for ref, want := range map[string]string{
		"abcdabcd1111": "warning: one", // full short ID
		"abcdabcd2":    "warning: two", // unique prefix
		legacy:         "warning: old", // 32-hex IDs keep working
		legacy[:8]:     "warning: old",
	} {
		got, err := s.Show(ref)
		if err != nil || !strings.Contains(got, want) {
			t.Fatalf("Show(%q) = %q, %v", ref, got, err)
		}
	}
	if _, err := s.Show("abcdabcd"); !errors.Is(err, domain.ErrAmbiguousRef) {
		t.Fatalf("shared prefix must be ambiguous, got %v", err)
	}
	if _, err := s.Show("abcdabc"); err == nil {
		t.Fatal("prefixes under 8 hex must be rejected")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// The same prefix in a second session is ambiguous for a workspace-wide lookup.
	s2, err := OpenOrCreate(root, workspace, strings.Repeat("b", 32), "claude|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	project(t, s2, map[string]string{"three": "abcdabcd3333"})
	_ = s2.Close()
	if _, _, err := FindByRef(root, workspace, "abcdabcd3"); err != nil {
		t.Fatalf("unique prefix across sessions: %v", err)
	}
	if _, _, err := FindByRef(root, workspace, "abcdabcd1"); err != nil {
		t.Fatalf("unique prefix across sessions: %v", err)
	}
	s3, err := OpenOrCreate(root, workspace, strings.Repeat("c", 32), "claude|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	project(t, s3, map[string]string{"four": "abcdabcd1112"})
	_ = s3.Close()
	if _, _, err := FindByRef(root, workspace, "abcdabcd111"); !errors.Is(err, domain.ErrAmbiguousRef) {
		t.Fatalf("prefix in two sessions must be ambiguous, got %v", err)
	}
}

func TestMintingAvoidsPrefixCollisions(t *testing.T) {
	d := domain.State{Decisions: map[string]domain.Decision{}}
	ids := []string{"aaaaaaaaaaaa", "aaaaaaaaaaaa", "bbbbbbbbbbbb"}
	next := func() (string, error) { id := ids[0]; ids = ids[1:]; return id, nil }
	for _, call := range []string{"one", "two"} {
		if _, _, err := domain.Project(&d, map[string]string{call: strings.Repeat(cargoProgress, 100)}, "", "", next, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if d.Decisions["two"].ID != "bbbbbbbbbbbb" {
		t.Fatalf("colliding ID was reused: %q", d.Decisions["two"].ID)
	}
}

func TestRecordFailureKeepsLatestCapped(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	workspace := t.TempDir()
	s, err := OpenOrCreate(root, workspace, strings.Repeat("d", 32), "claude|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxFailures+2; i++ {
		if err := s.RecordFailure(fmt.Sprintf("cmd %d", i), 1+i); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordFailure(strings.Repeat("x", 500), 143); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = OpenReadOnly(root, workspace, strings.Repeat("d", 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, _ := s.Failures()
	if len(got) != maxFailures || got[0].Command != "cmd 3" || got[len(got)-1].Exit != 143 ||
		len([]rune(got[len(got)-1].Command)) != maxFailureCommand {
		t.Fatalf("unexpected failure log after reopen: %+v", got)
	}
}
