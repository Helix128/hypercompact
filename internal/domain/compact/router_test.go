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

func TestStackCandidateCopiesNonidenticalFrames(t *testing.T) {
	const panicLine = "panic: 17 ms must not be exceeded\n"
	const frame = "example.(*worker).run(0x1)\n\t/src/worker.go:381 +0x17\n"
	neighbor := strings.Replace(frame, "+0x17", "+0x18", 1)
	const tail = "created by example.main in goroutine 1\n\t/src/main.go:19 +0x90\n"
	original := panicLine + strings.Repeat(frame, 5) + neighbor + frame + tail
	want := panicLine + frame + "[frame occurs 5 times in original lines 2:11]\n" +
		neighbor + frame + tail + "[recover]"
	if got := repeatStackFramesV1(original, "[recover]"); got != want {
		t.Fatalf("unexpected stack view: %q", got)
	}
}

func TestStackOffsetCandidateRequiresAdjacentMatchingFrames(t *testing.T) {
	const head = "fatal error: pool stopped\n"
	const frame = "pool.tick(0x2)\n\t/srv/pool.go:716 +0x7f\n"
	const label = "[Different instruction offset at /srv/pool.go:716: 0x2a]\n"
	changed := strings.Replace(frame, "+0x7f", "+0x2a", 1)
	for _, tc := range []struct {
		middle string
		want   bool
	}{
		{changed, true},
		{"goroutine 2 [running]:\n" + changed, false},
		{strings.Replace(changed, "tick(0x2)", "tick(0x8)", 1), false},
		{strings.Replace(changed, "pool.go:716", "pool.go:719", 1), false},
	} {
		original := head + strings.Repeat(frame, 8) + tc.middle + strings.Repeat(frame, 8)
		pinned, _ := Replay(StackFrameRangesV1, original, "ref", "")
		found := false
		for _, c := range Candidates("auto", original, "ref", "") {
			if c.Kind == "stack-offset-exceptions" {
				found = true
				if strings.Count(c.Text, label) != 1 || strings.Replace(c.Text, label, "", 1) != pinned {
					t.Fatalf("annotation modified pinned evidence: %q", c.Text)
				}
			}
		}
		if found != tc.want {
			t.Fatalf("annotation for %q: got %v, want %v", tc.middle, found, tc.want)
		}
	}
}
