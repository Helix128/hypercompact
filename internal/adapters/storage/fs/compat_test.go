package fs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"hypercompact/internal/domain/compact"
	domain "hypercompact/internal/domain/session"
)

func repeatedDiagnosticsOutput(n int) string {
	line := "src/generated/diagnostics/compiler_fixture.rs:10001:4: error[E0308]: expected u64, found u32\n"
	return strings.Repeat(line, n)
}

func TestCompat_UpgradesLegacyAndVersionedDecisions(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions")
	ws := t.TempDir()

	// Seed a legacy v1 store on disk alongside legacy kinds.
	s, sid, err := Create(root, ws, "claude-hook")
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	legacyInput := strings.Repeat("ok line\n", 700)
	legacyView, err := s.ProjectAuto("call-legacy", legacyInput)
	if err != nil {
		t.Fatalf("ProjectAuto failed: %v", err)
	}
	if legacyView == legacyInput {
		t.Fatalf("expected legacy auto projection to compact")
	}
	s.Close()

	// Rewrite state.json as v1 and remove meta.json to simulate a legacy v1 store.
	sdir := filepath.Join(root, sid)
	stData, err := os.ReadFile(filepath.Join(sdir, "state.json"))
	if err != nil {
		t.Fatalf("read state.json: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(stData, &raw); err != nil {
		t.Fatalf("unmarshal state.json: %v", err)
	}
	raw["version"] = 1
	raw["expires"] = time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
	delete(raw, "generation")
	v1Bytes, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal v1 state: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sdir, "state.json"), v1Bytes, 0600); err != nil {
		t.Fatalf("write v1 state: %v", err)
	}
	_ = os.Remove(filepath.Join(sdir, "meta.json"))

	// Reopen with current build: migrates v1 -> v2 and accepts codec/v1/* decisions alongside legacy ones.
	reopened, err := Open(root, ws, sid, "claude-hook")
	if err != nil {
		t.Fatalf("Open legacy v1 failed: %v", err)
	}
	diagInput := repeatedDiagnosticsOutput(100)
	routedView, err := reopened.ProjectRouted("call-v1-codec", "auto", diagInput, 10, func(c compact.Candidate) (compact.Costs, bool) {
		return compact.Costs{
			Text: compact.TokenCount{Tokens: len(c.Text) / 4},
		}, true
	})
	if err != nil {
		t.Fatalf("ProjectRouted failed: %v", err)
	}
	if !strings.Contains(routedView, "[recover:") {
		t.Fatalf("expected routed view with recovery pointer, got %q", routedView)
	}
	if err := reopened.VerifyPersisted(); err != nil {
		t.Fatalf("VerifyPersisted failed: %v", err)
	}
	reopened.Close()

	// Verify both legacy and codec/v1/* decisions are readable and recoverable via OpenReadOnly.
	ro, err := OpenReadOnly(root, ws, sid)
	if err != nil {
		t.Fatalf("OpenReadOnly failed: %v", err)
	}
	defer ro.Close()
	if err := ro.VerifyPersisted(); err != nil {
		t.Fatalf("OpenReadOnly VerifyPersisted failed: %v", err)
	}
	if ro.data.Decisions["call-v1-codec"].Kind != compact.DiagnosticsColumnarV1 {
		t.Fatalf("expected codec/v1/diagnostics-columnar kind, got %q", ro.data.Decisions["call-v1-codec"].Kind)
	}
	if got, err := ro.Show(ro.data.Decisions["call-legacy"].ID); err != nil || got != legacyInput {
		t.Fatalf("Show legacy failed: err=%v match=%v", err, got == legacyInput)
	}
	if got, err := ro.Show(ro.data.Decisions["call-v1-codec"].ID); err != nil || got != diagInput {
		t.Fatalf("Show codec/v1/* failed: err=%v match=%v", err, got == diagInput)
	}
}

func TestCompat_DowngradeSafety(t *testing.T) {
	original := strings.Repeat("line of output\n", 400)
	badDecision := domain.Decision{
		ID:       "0123456789abcdef0123456789abcdef",
		Kind:     "codec/v99/future",
		Hash:     domain.Hash(original),
		Original: original,
		View:     "future-view",
	}
	// An unknown kind cannot be replayed: its view is unverified, but its original
	// stays recoverable while the hash holds.
	if domain.VerifyDecision(badDecision, defaultRecoverCmd) || !domain.FutureKind(badDecision, defaultRecoverCmd) {
		t.Fatalf("unknown codec/v99/future must be a future kind, not a verified view")
	}
	badDecision.Original += "x"
	if domain.FutureKind(badDecision, defaultRecoverCmd) {
		t.Fatalf("expected a hash mismatch to be rejected")
	}
	badDecision.Original = original

	root := filepath.Join(t.TempDir(), "sessions")
	ws := t.TempDir()
	s, sid, err := Create(root, ws, "codex-hook")
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// New write with unknown codec falls back to literal without assigning an artifact ID.
	got, err := s.ProjectKind("call-unknown", "codec/v99/future", original)
	if err != nil {
		t.Fatalf("ProjectKind with unknown codec failed: %v", err)
	}
	if got != original {
		t.Fatalf("expected unknown codec write to fall back to literal")
	}
	if s.data.Decisions["call-unknown"].ID != "" {
		t.Fatalf("expected no artifact ID for unknown codec fallback, got %q", s.data.Decisions["call-unknown"].ID)
	}

	// Default mode emits only legacy kinds so older builds can read default stores.
	diagInput := repeatedDiagnosticsOutput(100)
	if _, err := s.ProjectAuto("call-default-auto", diagInput); err != nil {
		t.Fatalf("ProjectAuto failed: %v", err)
	}
	if _, err := s.Project("call-default-raw", original); err != nil {
		t.Fatalf("Project failed: %v", err)
	}
	for _, id := range []string{"call-default-auto", "call-default-raw"} {
		dec := s.data.Decisions[id]
		if strings.HasPrefix(dec.Kind, "codec/") {
			t.Fatalf("default mode emitted versioned codec %q for %s", dec.Kind, id)
		}
	}

	// Persisted unknown codec/v99/future passes VerifyPersisted (hash-only check).
	s.data.Decisions["call-future"] = badDecision
	if err := s.save(s.data); err != nil {
		t.Fatalf("save failed: %v", err)
	}
	s.Close()

	ro, err := OpenReadOnly(root, ws, sid)
	if err != nil {
		t.Fatalf("OpenReadOnly failed: %v", err)
	}
	defer ro.Close()
	if err := ro.VerifyPersisted(); err != nil {
		t.Fatalf("unknown codec/v99/future decision must not break VerifyPersisted: %v", err)
	}
}

func TestCompat_QuotasAndSecurity(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions")
	ws := t.TempDir()
	s, sid, err := Create(root, ws, "hc-proxy")
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// 1 MiB artifact cap: > 1 MiB input is kept literal.
	overCap := strings.Repeat("a", (1<<20)+64)
	got, err := s.ProjectAuto("call-over-1mib", overCap)
	if err != nil {
		t.Fatalf("ProjectAuto over 1 MiB failed: %v", err)
	}
	if got != overCap || s.data.Decisions["call-over-1mib"].ID != "" {
		t.Fatalf("expected >1 MiB artifact to remain literal")
	}

	// 64 MiB store cap: writing past maxStore falls back to literal without failing.
	chunk := strings.Repeat("z\n", 450000) // ~900 KB per decision (~1.8 MB JSON with Original)
	for i := 0; i < 40; i++ {
		callID := "call-quota-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		_, err := s.Project(callID, chunk+callID)
		if err != nil {
			t.Fatalf("Project %s failed unexpectedly: %v", callID, err)
		}
	}
	// Verify state.json never exceeded maxStore.
	fi, err := os.Stat(filepath.Join(root, sid, "state.json"))
	if err != nil {
		t.Fatalf("stat state.json: %v", err)
	}
	if fi.Size() > maxStore {
		t.Fatalf("state.json exceeded 64 MiB cap: %d > %d", fi.Size(), maxStore)
	}
	s.Close()

	// Metadata cap (> 1 MiB meta.json rejected on Open).
	metaPath := filepath.Join(root, sid, "meta.json")
	if err := os.WriteFile(metaPath, []byte(strings.Repeat(" ", maxMetadata+16)), 0600); err != nil {
		t.Fatalf("write oversized meta.json: %v", err)
	}
	if _, err := OpenReadOnly(root, ws, sid); err == nil {
		t.Fatalf("expected oversized meta.json to be rejected")
	}

	// Symlink and permission rejection.
	symRoot := filepath.Join(t.TempDir(), "symroot")
	t.Run("rejects symlinked root", func(t *testing.T) {
		if err := os.Symlink(root, symRoot); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink privilege unavailable: %v", err)
			}
			t.Fatal(err)
		}
		defer os.Remove(symRoot)
		if _, _, err := Create(symRoot, ws, "hc-proxy"); err == nil {
			t.Fatal("expected symlinked session root to be rejected")
		}
	})

	root2 := filepath.Join(t.TempDir(), "sessions2")
	s2, sid2, err := Create(root2, ws, "hc-proxy")
	if err != nil {
		t.Fatalf("Create s2 failed: %v", err)
	}
	s2.Close()
	statePath2 := filepath.Join(root2, sid2, "state.json")
	makeStatePublic(t, statePath2)
	if _, err := OpenReadOnly(root2, ws, sid2); err == nil {
		t.Fatalf("expected publicly readable state.json to be rejected")
	}
}

func TestCompat_MultiClientWorkspaceIsolation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions")
	wsA := t.TempDir()
	wsB := t.TempDir()

	clients := []string{"claude-hook", "codex-hook", "agy-hook", "hc-proxy", "mcp"}
	refsA := map[string]string{}
	for _, client := range clients {
		s, sid, err := Create(root, wsA, client)
		if err != nil {
			t.Fatalf("Create %s in wsA failed: %v", client, err)
		}
		payload := strings.Repeat("ok line\n", 700) + client
		if _, err := s.ProjectAuto("call-"+client, payload); err != nil {
			t.Fatalf("ProjectAuto %s failed: %v", client, err)
		}
		refsA[sid] = s.data.Decisions["call-"+client].ID
		if refsA[sid] == "" {
			t.Fatalf("expected artifact ref for %s", client)
		}
		s.Close()
	}

	sB, sidB, err := Create(root, wsB, "codex-hook")
	if err != nil {
		t.Fatalf("Create in wsB failed: %v", err)
	}
	if _, err := sB.ProjectAuto("call-wsB", strings.Repeat("ok line\n", 700)+"wsB"); err != nil {
		t.Fatalf("ProjectAuto wsB failed: %v", err)
	}
	refB := sB.data.Decisions["call-wsB"].ID
	sB.Close()

	// Workspace A sees all 5 client sessions, never wsB.
	listA, err := ListSessions(root, wsA)
	if err != nil {
		t.Fatalf("ListSessions wsA failed: %v", err)
	}
	if len(listA) != len(clients) {
		t.Fatalf("expected %d sessions in wsA, got %d", len(clients), len(listA))
	}
	for _, sum := range listA {
		if sum.ID == sidB {
			t.Fatalf("wsB session %s leaked into wsA listing", sidB)
		}
	}
	if _, _, err := FindByRef(root, wsA, refB); err == nil {
		t.Fatalf("expected FindByRef in wsA to reject wsB ref %s", refB)
	}
	for sid, ref := range refsA {
		_, foundSID, err := FindByRef(root, wsA, ref)
		if err != nil || foundSID != sid {
			t.Fatalf("expected FindByRef(%s) -> %s, got %s (err=%v)", ref, sid, foundSID, err)
		}
	}

	// Opening wsA session from wsB must fail.
	for sid := range refsA {
		if _, err := OpenReadOnly(root, wsB, sid); err == nil {
			t.Fatalf("expected OpenReadOnly from wsB on wsA session %s to fail", sid)
		}
	}
}
