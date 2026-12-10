package compact

import (
	"fmt"
	"strings"
	"testing"
)

func TestShortIDMarker(t *testing.T) {
	view := fold(strings.Repeat(cargoProgress, 100), "1a2b3c4d5e6f")
	want := "[hypercompact: omitted 98 repeated progress lines, original lines 2-99; recover: hypercomp show 1a2b3c4d5e6f]\n"
	if !strings.Contains(view, want) {
		t.Fatalf("marker = %q", view)
	}
}

func TestExitNote(t *testing.T) {
	if got := ExitNote(1); got != "[hypercompact: exit=1]\n" {
		t.Fatal(got)
	}
	if got := ExitNote(143); got != "[hypercompact: exit=143; terminated by signal; output may be partial]\n" {
		t.Fatal(got)
	}
}

func TestFoldPersistentKeepsDiagnosticsAndSummary(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "Downloading package number %d of the dependency tree\n", i)
	}
	b.WriteString("npm warn deprecated inflight: no longer supported\n")
	b.WriteString("added 300 packages\n")
	original := b.String()

	view := FoldPersistent(original, "1a2b3c4d5e6f", "")
	want := "[hypercompact: 302 output lines folded, effect persists on disk; recover: hypercomp show 1a2b3c4d5e6f]\n" +
		"npm warn deprecated inflight: no longer supported\n" +
		"added 300 packages\n"
	if view != want {
		t.Fatalf("view = %q", view)
	}
	if rep := VerifyProtectedInvariants(original, view); !rep.Passed {
		t.Fatalf("persistent fold dropped protected evidence: %+v", rep.Violations)
	}
	if FoldPersistent(original, "1a2b3c4d5e6f", "") != view {
		t.Fatal("persistent fold must be deterministic for replay verification")
	}
}

func TestFoldPersistentFallsBackWhenNotSmaller(t *testing.T) {
	// Every line is a diagnostic, so a status line would save nothing.
	original := strings.Repeat("warning: unused variable in generated module\n", 200)
	if got := FoldPersistent(original, "1a2b3c4d5e6f", ""); got != foldWithRecover(original, "1a2b3c4d5e6f", defaultRecoverCmd) {
		t.Fatalf("expected regular fold fallback, got %q", got[:80])
	}
}

func TestFoldPersistentFallsBackWhenInvariantsWouldBreak(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 150; i++ {
		fmt.Fprintf(&b, "   Compiling crate_%03d v1.2.%d (/work/crates/crate_%03d)\n", i, i, i)
	}
	b.WriteString("    Finished `release` profile [optimized] target(s) in 41.20s\n")
	original := b.String()
	if got := FoldPersistent(original, "1a2b3c4d5e6f", ""); strings.Contains(got, "effect persists") {
		t.Fatalf("persistent fold dropped versions and paths: %q", got[:120])
	}
}

func TestPersistentAppliesOnlyWhenStatusViewIsUsed(t *testing.T) {
	var npm strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&npm, "Downloading package number %d of the dependency tree\n", i)
	}
	npm.WriteString("added 300 packages\n")
	if !PersistentApplies(npm.String()) {
		t.Fatal("expected the persistent status view for a plain install log")
	}
	var cargo strings.Builder
	for i := 0; i < 150; i++ {
		fmt.Fprintf(&cargo, "   Compiling crate_%03d v1.2.%d (/work/crates/crate_%03d)\n", i, i, i)
	}
	if PersistentApplies(cargo.String()) {
		t.Fatal("versions and paths must keep the output's own kind and fold")
	}
}

func TestFoldGenericDoesNotListHexAddresses(t *testing.T) {
	var b strings.Builder
	for i := range 180 {
		fmt.Fprintf(&b, "[2026-12-01 10:00:%02d] worker=%d addr=0x%08x processed item %03d ok\n", i%60, i%4, i*4096, i)
	}
	b.WriteString("warning: generic_log_sentinel\n")
	view := foldGeneric(b.String(), "1a2b3c4d5e6f", "hypercomp show")
	if strings.Contains(view, "~ ") || len(view) > 1500 {
		t.Fatalf("hex addresses must not be listed as unique keys, len=%d\n%s", len(view), view)
	}
}
