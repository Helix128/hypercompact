package compact

import (
	"fmt"
	"strings"
	"testing"
)

const literalControlFixture = "test result: ok. 2 passed; 0 failed\nALPHA_LITERAL_SENTINEL\n"

func cargoProgressOutput() string {
	return strings.Repeat("    Blocking waiting for file lock on build directory\n", 120) +
		"warning: bench_progress_sentinel\ntest result: ok. 12 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out\n"
}

func TestExistingFoldBeatsLiteral(t *testing.T) {
	p := DefaultCostPolicy()
	orig := cargoProgressOutput()
	kind, view := SelectReplayWithApproved("auto", orig, "id", "", p.MinimumSavings, p.Approved, p.Evaluate)
	if view == orig || len(view) >= len(orig) || kind != "auto" {
		t.Fatalf("expected existing-fold view for kind auto, got kind=%q len=%d (orig %d)", kind, len(view), len(orig))
	}
	if replay, ok := Replay(kind, orig, "id", ""); !ok || replay != view {
		t.Fatal("replay did not reproduce the existing-fold view")
	}
	if !VerifyProtectedInvariants(orig, view).Passed {
		t.Fatal("selected view violates protected invariants")
	}
	selected := SelectWithPolicy(Candidates("auto", orig, "id", ""), p)
	if selected.Kind != ExistingFold {
		t.Fatalf("selected %q, want %q", selected.Kind, ExistingFold)
	}
}

func TestLiteralControlStaysLiteral(t *testing.T) {
	p := DefaultCostPolicy()
	kind, view := SelectReplayWithApproved("auto", literalControlFixture, "id", "", p.MinimumSavings, p.Approved, p.Evaluate)
	if kind != "auto" || view != literalControlFixture {
		t.Fatalf("literal control changed: kind=%q view=%q", kind, view)
	}
}

func TestExistingFoldRequiresInvariantsAndApproval(t *testing.T) {
	cost := func(c Candidate) (Costs, bool) {
		if c.Kind == "literal" {
			return Costs{Text: TokenCount{Tokens: 100}}, true
		}
		return Costs{Text: TokenCount{Tokens: 10}}, true
	}
	good := []Candidate{{Kind: "literal", Verified: true, Recoverable: true}, {Kind: ExistingFold, Verified: true, Recoverable: true}}
	approved := map[string]bool{ExistingFold: true}
	if got := Select(good, 1, approved, cost); got.Kind != ExistingFold {
		t.Fatalf("verified existing-fold not selected: %q", got.Kind)
	}
	if got := Select(good, 1, map[string]bool{}, cost); got.Kind != "literal" {
		t.Fatalf("unapproved existing-fold selected: %q", got.Kind)
	}
	bad := []Candidate{good[0], {Kind: ExistingFold, Verified: false, Recoverable: true}}
	if got := Select(bad, 1, approved, cost); got.Kind != "literal" {
		t.Fatalf("invariant-failing existing-fold selected: %q", got.Kind)
	}
	// Candidates must mark a fold unverified when invariants fail for it.
	for _, c := range Candidates("auto", cargoProgressOutput(), "id", "") {
		if c.Kind == ExistingFold && c.Verified != VerifyProtectedInvariants(cargoProgressOutput(), c.Text).Passed {
			t.Fatal("Verified does not track VerifyProtectedInvariants")
		}
	}
}

func TestReplayFailsClosedOnUnknownVersion(t *testing.T) {
	p := DefaultCostPolicy()
	orig := cargoProgressOutput()
	kind, view := SelectReplayWithApproved("codec/v99/future", orig, "id", "", p.MinimumSavings, p.Approved, p.Evaluate)
	if kind != "codec/v99/future" || view != orig {
		t.Fatalf("unknown version did not fail closed: kind=%q", kind)
	}
	if _, ok := Replay("codec/v99/future", orig, "id", ""); ok {
		t.Fatal("Replay accepted an unknown codec version")
	}
}

func TestExistingFoldOnlyWhenNoCodec(t *testing.T) {
	cost := func(c Candidate) (Costs, bool) {
		n := map[string]int{"literal": 100, ExistingFold: 5, TableSchemaV1: 50}[c.Kind]
		return Costs{Text: TokenCount{Tokens: n}}, true
	}
	approved := map[string]bool{ExistingFold: true, TableSchemaV1: true}
	lit := Candidate{Kind: "literal", Verified: true, Recoverable: true}
	fold := Candidate{Kind: ExistingFold, Verified: true, Recoverable: true}
	codec := Candidate{Kind: TableSchemaV1, Verified: true, Recoverable: true}
	if got := Select([]Candidate{lit, fold, codec}, 1, approved, cost); got.Kind != TableSchemaV1 {
		t.Fatalf("with a codec selected %q", got.Kind)
	}
	if got := Select([]Candidate{lit, fold}, 1, approved, cost); got.Kind != ExistingFold {
		t.Fatalf("without a codec selected %q", got.Kind)
	}
	// A codec that does not clear the savings bar must not force the literal output.
	weak := func(c Candidate) (Costs, bool) {
		n := map[string]int{"literal": 100, ExistingFold: 5, TableSchemaV1: 97}[c.Kind]
		return Costs{Text: TokenCount{Tokens: n}}, true
	}
	if got := Select([]Candidate{lit, fold, codec}, 8, approved, weak); got.Kind != ExistingFold {
		t.Fatalf("weak codec should fall back to existing-fold, got %q", got.Kind)
	}
	unverified := codec
	unverified.Verified = false
	if got := Select([]Candidate{lit, fold, unverified}, 1, approved, cost); got.Kind != ExistingFold {
		t.Fatalf("unverified codec should not block fold, got %q", got.Kind)
	}
}

func TestProgressCountersAreNotProtectedPaths(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&b, "[%d/120] Compiling module_%d\n", i, i)
	}
	original := b.String()
	view := "[1/120] Compiling module_1\n[hypercompact: omitted 118 lines]\n[120/120] Compiling module_120\n"
	for _, v := range VerifyProtectedInvariants(original, view).Violations {
		if v.Class == "file-paths" {
			t.Fatalf("progress counter treated as a path: %+v", v)
		}
	}
	if VerifyProtectedInvariants("see src/main.go\n", "see\n").Passed {
		t.Fatal("real paths must stay protected")
	}
}
