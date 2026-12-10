package compact

import (
	"fmt"
	"strings"
	"testing"
)

func TestFoldFailingPytest(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 250; i++ {
		fmt.Fprintf(&b, "tests/test_calc.py::test_regular_%03d PASSED\n", i)
	}
	b.WriteString("FAILED tests/test_calc.py::test_vip_discount_exact - ERR_1234 expected 80 got 100\n")
	b.WriteString("E   assert 100 == 80\n")
	orig := b.String()

	out := Compact("failing-test", orig, "id1", "")
	if len(out)*2 >= len(orig) {
		t.Fatalf("expected >50%% reduction, got %d -> %d", len(orig), len(out))
	}
	for _, want := range []string{
		"FAILED tests/test_calc.py::test_vip_discount_exact - ERR_1234 expected 80 got 100",
		"E   assert 100 == 80",
		"[hypercompact: omitted ",
		"hypercomp show id1 --lines ",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestFoldFailingGoAndCargoTests(t *testing.T) {
	var goOut strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&goOut, "=== RUN   TestWorker_%03d\n--- PASS: TestWorker_%03d (0.00s)\n", i, i)
	}
	goOut.WriteString("=== RUN   TestBroken\n    worker_test.go:42: got 1 want 2\n--- FAIL: TestBroken (0.00s)\nFAIL\n")
	resGo := Compact("failing-test", goOut.String(), "id2", "")
	if len(resGo) >= len(goOut.String()) || !strings.Contains(resGo, "--- FAIL: TestBroken") || !strings.Contains(resGo, "worker_test.go:42: got 1 want 2") {
		t.Fatalf("go failing test compaction failed:\n%s", resGo)
	}

	var cargoOut strings.Builder
	cargoOut.WriteString("running 101 tests\n")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&cargoOut, "test svc::case_%03d ... ok\n", i)
	}
	cargoOut.WriteString("test svc::case_fail ... FAILED\nfailures:\n---- svc::case_fail stdout ----\npanicked at src/lib.rs:10\n")
	resCargo := Compact("failing-test", cargoOut.String(), "id3", "")
	if len(resCargo) >= len(cargoOut.String()) || !strings.Contains(resCargo, "test svc::case_fail ... FAILED") || !strings.Contains(resCargo, "panicked at src/lib.rs:10") {
		t.Fatalf("cargo failing test compaction failed:\n%s", resCargo)
	}
}

func TestFoldFailingPreservesShortOrCompilerErrors(t *testing.T) {
	errOut := "config validation failed: CFG_ERR_1234\nhint: check TIMEOUT\n"
	if got := Compact("failing-test", errOut, "id4", ""); got != errOut {
		t.Fatalf("short failing output modified: %q", got)
	}
	compileErr := strings.Repeat("src/main.go:12:5: undefined: foo\n", 30)
	if got := Compact("failing-test", compileErr, "id5", ""); got != compileErr {
		t.Fatalf("compiler errors should not be folded:\n%s", got)
	}
}

func TestFoldFailingFallsBackToGeneric(t *testing.T) {
	orig := fxTimestampLog(400)
	out := Compact("failing-test", orig, "idlog", "")
	if len(out)*2 >= len(orig) {
		t.Fatalf("expected >50%% reduction for exit!=0 log, got %d -> %d", len(orig), len(out))
	}
	if !strings.Contains(out, "ERROR upstream refused connection to 10.0.0.7:5432") {
		t.Fatalf("ERROR line lost:\n%s", out)
	}
	if !strings.Contains(out, "hypercomp show idlog --lines ") {
		t.Fatalf("no recover pointer:\n%s", out)
	}
}

func TestFoldFailingKeepsEveryDiagnosticLine(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "INFO tick %d\n", i)
		if i%50 == 25 {
			fmt.Fprintf(&b, "ERROR failure code E%04d in unit %d\n", 1000+i, i)
		}
	}
	orig := b.String()
	out := Compact("failing-test", orig, "iddiag", "")
	if len(out) >= len(orig) {
		t.Fatalf("not compacted: %d -> %d", len(orig), len(out))
	}
	for _, l := range strings.SplitAfter(orig, "\n") {
		if strings.Contains(l, "ERROR") && !strings.Contains(out, l) {
			t.Fatalf("diagnostic line dropped: %q", l)
		}
	}
}

func TestPassingRunsWithDiagnosticWordsInTestNames(t *testing.T) {
	orig := fxGoErrorNames(150)
	if out := Compact("failing-test", orig, "idnames", ""); len(out)*10 > len(orig) {
		t.Fatalf("go -v ratio too weak with Error/Failover names: %d -> %d", len(orig), len(out))
	}
	var b strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&b, "tests/test_io.py::test_error_path_%03d PASSED\n", i)
	}
	b.WriteString("FAILED tests/test_io.py::test_failover - assert 1 == 2\n")
	out := Compact("failing-test", b.String(), "idpy", "")
	if len(out)*5 > len(b.String()) || !strings.Contains(out, "FAILED tests/test_io.py::test_failover - assert 1 == 2") {
		t.Fatalf("pytest error-named passes not folded or failure lost:\n%s", out)
	}
	if mixed, ok := mixedTestsView(orig3(), "idm", "", ""); !ok || len(mixed)*5 > len(orig3()) {
		t.Fatalf("mixed view failed for error-named tests")
	}
	// A real failure inside the run must stay visible.
	failing := fxGoErrorNames(40) + "=== RUN   TestBad\n    x_test.go:3: boom\n--- FAIL: TestBad (0.00s)\n"
	if out := Compact("failing-test", failing, "idf", ""); !strings.Contains(out, "--- FAIL: TestBad") || !strings.Contains(out, "x_test.go:3: boom") {
		t.Fatalf("failure dropped:\n%s", out)
	}
}

func orig3() string { return fxGoErrorNames(150) }

func TestDiagnosticsColumnarOnDefaultPath(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&b, "internal/domain/compact/some_long_file_name.go:%d:%d: error: undefined: sym%d\n", 10+i, 1+i%8, i)
	}
	orig := b.String()
	for _, kind := range []string{"auto", "failing-test"} {
		out := Compact(kind, orig, "iddc", "")
		if len(out) >= len(orig)*8/10 || !strings.Contains(out, "File: internal/domain/compact/some_long_file_name.go") {
			t.Fatalf("kind=%s columnar view not used: %d -> %d\n%.200s", kind, len(orig), len(out), out)
		}
		for i := 0; i < 120; i++ {
			if want := fmt.Sprintf("%d:%d: error: undefined: sym%d\n", 10+i, 1+i%8, i); !strings.Contains(out, want) {
				t.Fatalf("kind=%s lost diagnostic %q", kind, want)
			}
		}
	}
}
