package compact

import (
	"math"
	"strings"
	"testing"
)

func TestRouterCandidates(t *testing.T) {
	orig := strings.Repeat("internal/domain/compact/very_long_directory_path/file_a.go:10: match\n", 8)
	cands := Candidates("search", orig, "ref", "")
	if len(cands) < 2 || cands[0].Kind != "literal" {
		t.Fatalf("expected literal and search candidates, got %+v", cands)
	}
	foundGrouped := false
	for _, c := range cands {
		if c.Kind == SearchGroupedV1 && c.Verified {
			foundGrouped = true
		}
	}
	if !foundGrouped {
		t.Fatalf("expected verified %s candidate, got %+v", SearchGroupedV1, cands)
	}
}

func TestRouterChargesRecoveryAndRejectsTokenGrowth(t *testing.T) {
	original := strings.Repeat("src/main.rs:10001:4: error[E0308]: expected u64, found u32\n", 10)
	candidates := Candidates("auto", original, "ref", "")
	allowed := map[string]bool{DiagnosticsColumnarV1: true, "existing-fold": true}
	for _, tc := range []struct {
		tokens   int
		recovery float64
		want     string
	}{
		{10, 30, DiagnosticsColumnarV1},
		{101, 0, "literal"},
		{10, 96, "literal"},
		{10, math.NaN(), "literal"},
	} {
		got := Select(candidates, 5, allowed, func(c Candidate) (Costs, bool) {
			switch c.Kind {
			case "literal":
				return Costs{Text: TokenCount{Tokens: 100}}, true
			case "existing-fold":
				return Costs{Text: TokenCount{Tokens: 1}}, true
			default:
				return Costs{Text: TokenCount{Tokens: tc.tokens}, ExpectedRecovery: tc.recovery}, true
			}
		})
		if got.Kind != tc.want {
			t.Errorf("cost case %+v selected %q", tc, got.Kind)
		}
	}
}

func TestDiagnosticViewsKeepLocationsAndMessages(t *testing.T) {
	const original = "src/main.rs:10001:4: error[E0308]: expected u64, found u32\n" +
		"src/main.rs:10003:9: warning: must not exceed 17 ms\n" +
		"src/main.rs:10003:11: note: type alias used here\n" +
		"src/main.rs:37:4: fatal error: missing dependency v2.1.0\n"
	col, ok := diagnosticsColumnarView(original, "[recover]", false)
	if !ok {
		t.Fatalf("expected columnar diagnostics view")
	}
	rows := strings.Split(col, "\n")
	rows = rows[len(rows)-5 : len(rows)-1]
	positions := []string{"10001", "10003", "10003", "37"}
	for n, line := range strings.Split(strings.TrimSuffix(original, "\n"), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if rows[n] != positions[n]+":"+parts[2] {
			t.Fatalf("columnar row %d: %q", n, rows[n])
		}
	}
	for _, bad := range []string{
		original + "   at src/other.rs:4",
		strings.Replace(original, "10003", "010003", 1),
		strings.Replace(original, "src/main.rs:37:", "src/other.rs:37:", 1),
		strings.ReplaceAll(original, "\n", "\r\n"),
	} {
		if _, ok := diagnosticsColumnarView(bad, "[recover]", false); ok {
			t.Fatalf("expected literal fallback for invalid input: %q", bad)
		}
	}
}

func TestRouterChargesCacheReadsAndWrites(t *testing.T) {
	candidates := []Candidate{
		{Kind: "literal", Verified: true, Recoverable: true},
		{Kind: "view", Verified: true, Recoverable: true},
	}
	for _, tc := range []struct {
		readSavings, writePremium float64
		want                      string
	}{
		{0, 0, "view"},
		{90, 0, "literal"},
		{0, 20, "literal"},
		{101, 0, "literal"}, // unusable baseline fails open
		{0, math.Inf(1), "literal"},
	} {
		selected := Select(candidates, 1, map[string]bool{"view": true}, func(c Candidate) (Costs, bool) {
			if c.Kind == "literal" {
				return Costs{Text: TokenCount{Tokens: 100}, CacheReadSavings: tc.readSavings}, true
			}
			return Costs{Text: TokenCount{Tokens: 80}, CacheWritePremium: tc.writePremium}, true
		})
		if selected.Kind != tc.want {
			t.Errorf("cost case %+v selected %q", tc, selected.Kind)
		}
	}
}

func TestUnpinnedCodecsJSONRepeatAndDeps(t *testing.T) {
	got := Candidates("structured", `{ "b": -0, "a": 1e-4, "b": "not \\u2603" }`, "ref", "")
	if got[len(got)-1].Text != "{\"b\":-0,\"a\":1e-4,\"b\":\"not \\\\u2603\"}\n[recover: hc-hooks show ref]" {
		t.Fatalf("JSON changed a lexeme or key order: %+v", got)
	}

	repeatInput := strings.Repeat(cargoProgress, 100) + "warning: v2 must not exceed 17 ms\n"
	cands := Candidates("auto", repeatInput, "ref", "")
	foundRepeat := false
	for _, c := range cands {
		if c.Kind == "repeat-ranges" && strings.Contains(c.Text, "warning: v2 must not exceed 17 ms\n") {
			foundRepeat = true
		}
	}
	if !foundRepeat {
		t.Fatalf("expected repeat-ranges candidate, got %+v", cands)
	}

	const rows = "   Compiling zeta v1.2.3-rc.1+meta\n" +
		"   Compiling alpha v1.2.3-rc.1+meta\n" +
		"   Compiling zeta v1.2.3-rc.1+meta\n" +
		"   Compiling beta v1.2.3-rc.1+meta\n"
	const rest = "   Compiling beta v2.0.0\n" +
		"   Downloaded beta v2.0.0\n" +
		"   Compiling gamma v2.0.0 (/local/path)\n" +
		"warning: v2.0.0 must not be used on arm64\n"
	want := "   Compiling v1.2.3-rc.1+meta (packages, original lines 1:4):\nzeta\nalpha\nzeta\nbeta\n" +
		rest + "[recover]"
	if got := dependencyVersionRuns(rows+rest, "[recover]"); got != want {
		t.Fatalf("dependency view = %q", got)
	}
	if got := dependencyVersionRuns(rest, "[recover]"); got != rest {
		t.Fatalf("unqualified records changed: %q", got)
	}
}
