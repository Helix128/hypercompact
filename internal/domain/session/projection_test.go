package session

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestProjectionReplayAndHistory(t *testing.T) {
	state := State{Decisions: map[string]Decision{}}
	original := strings.Repeat("    Blocking waiting for file lock on build directory\n", 100)
	view, changed, err := Project(&state, map[string]string{"call": original}, "", "hc-hooks show", func() (string, error) { return "reference", nil }, nil, nil)
	if err != nil || !changed || view["call"] == original || !VerifyDecision(state.Decisions["call"], "hc-hooks show") {
		t.Fatalf("projection failed: %v", err)
	}
	if _, _, err = Project(&state, map[string]string{"call": "different"}, "", "hc-hooks show", nil, nil, nil); !errors.Is(err, ErrDiverged) {
		t.Fatalf("expected divergence, got %v", err)
	}
	h := History{Items: []string{"a", "b"}, Digest: Digest([]string{"a", "b"}), Policy: "p"}
	if err = h.Check([]string{"a", "b", "c"}, "", "p"); err != nil {
		t.Fatal(err)
	}
	if err = h.Check([]string{"different"}, "", "p"); !errors.Is(err, ErrDiverged) {
		t.Fatalf("expected history divergence, got %v", err)
	}
	encoded, err := json.Marshal(State{History: h, Stats: Stats{HookEligible: 1}, RecoverCmd: "hc-hooks show"})
	if err != nil || !strings.Contains(string(encoded), `"eligible_bash_events":1`) || !strings.Contains(string(encoded), `"recover_cmd":"hc-hooks show"`) {
		t.Fatalf("state format: %s, %v", encoded, err)
	}
}

// A decision from a newer build (unknown codec kind) must not break the session:
// its unverifiable view is never shown; the hash-checked original is presented
// instead, and a tampered original is still an error.
func TestProjectKeepsViewOfUnknownKind(t *testing.T) {
	original := strings.Repeat("payload line\n", 400)
	d := Decision{ID: "ref1", Kind: "codec/future-kind-v9", Hash: Hash(original), Original: original, View: "future view"}
	state := State{Decisions: map[string]Decision{"call": d}}
	view, _, err := Project(&state, map[string]string{"call": original}, "", "hc-hooks show", nil, nil, nil)
	if err != nil || view["call"] != original {
		t.Fatalf("unknown kind: view=%q err=%v", view["call"], err)
	}
	if err := VerifyDecisions(state.Decisions, state.Decisions, "hc-hooks show"); err != nil {
		t.Fatalf("VerifyDecisions: %v", err)
	}
	d.Original = "tampered"
	state.Decisions["call"] = d
	if _, _, err := Project(&state, map[string]string{"call": original}, "", "hc-hooks show", nil, nil, nil); err == nil {
		t.Fatal("hash mismatch must remain an integrity error")
	}
}
