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
	view, changed, err := Project(&state, map[string]string{"call": original}, "", "hc-hooks show", func() (string, error) { return "reference", nil }, nil)
	if err != nil || !changed || view["call"] == original || !VerifyDecision(state.Decisions["call"], "hc-hooks show") {
		t.Fatalf("projection failed: %v", err)
	}
	if _, _, err = Project(&state, map[string]string{"call": "different"}, "", "hc-hooks show", nil, nil); !errors.Is(err, ErrDiverged) {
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
