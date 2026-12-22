package compact

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The layouts below are copied from real `go test -v`, `cargo test`,
// `node --test`, `pytest -v -s` and `ctest -V` runs.

const failText = "Net(1000, 100) = 1000, want 900\n"

// runner renders n tests; msg holds what each failing test prints.
type runner func(n int, name func(int) string, msg map[int]string) string

func goSerial(n int, name func(int) string, msg map[int]string) string {
	return "=== RUN   TestNet\n" + numbered(n, func(b *strings.Builder, i int) {
		fmt.Fprintf(b, "=== RUN   TestNet/%s\n    a_test.go:14: checking quantity %d\n%s", name(i), i, msg[i])
	}) + goSummary("TestNet", n, name, msg)
}

func goParallel(n int, name func(int) string, msg map[int]string) string {
	return "=== RUN   TestNet\n" + numbered(n, func(b *strings.Builder, i int) {
		fmt.Fprintf(b, "=== RUN   TestNet/%[1]s\n=== PAUSE TestNet/%[1]s\n", name(i))
	}) + numbered(n, func(b *strings.Builder, i int) {
		// The message of an interleaved test follows its second CONT.
		fmt.Fprintf(b, "=== CONT  TestNet/%s\n    a_test.go:14: checking quantity %d\n", name(i), i)
		if msg[i] != "" {
			fmt.Fprintf(b, "=== CONT  TestNet/%s\n    a_test.go:14: checking other\n=== NAME  TestNet/%s\n%s", name((i+1)%n), name(i), msg[i])
		}
	}) + goSummary("TestNet", n, name, msg)
}

func goSummary(parent string, n int, name func(int) string, msg map[int]string) string {
	return "--- FAIL: " + parent + " (0.02s)\n" + numbered(n, func(b *strings.Builder, i int) {
		status := "PASS"
		if msg[i] != "" {
			status = "FAIL"
		}
		fmt.Fprintf(b, "    --- %s: %s/%s (0.00s)\n", status, parent, name(i))
	}) + "FAIL\nFAIL\texample.com/app/price\t0.080s\nFAIL\n"
}

// cargoSerial is `cargo test -- --nocapture --test-threads=1`.
func cargoSerial(n int, name func(int) string, msg map[int]string) string {
	return fmt.Sprintf("\nrunning %d tests\n", n) + numbered(n, func(b *strings.Builder, i int) {
		result := "ok"
		if msg[i] != "" {
			result = "FAILED"
		}
		fmt.Fprintf(b, "test %s ... checking quantity\n%steardown done\n%s\n", name(i), msg[i], result)
	}) + "\nfailures:\n\ntest result: FAILED.\n"
}

// cargoCaptured is plain `cargo test`: output follows under the test's header.
func cargoCaptured(n int, name func(int) string, msg map[int]string) string {
	var failed []int
	for i := range n {
		if msg[i] != "" {
			failed = append(failed, i)
		}
	}
	return fmt.Sprintf("\nrunning %d tests\n", n) + numbered(n, func(b *strings.Builder, i int) {
		result := "ok"
		if msg[i] != "" {
			result = "FAILED"
		}
		fmt.Fprintf(b, "test %s ... %s\n", name(i), result)
	}) + "\nfailures:\n\n" + numbered(len(failed), func(b *strings.Builder, k int) {
		i := failed[k]
		fmt.Fprintf(b, "---- %s stdout ----\nchecking quantity\n%steardown done\n\n", name(i), msg[i])
	}) + "\nfailures:\n" + numbered(len(failed), func(b *strings.Builder, k int) {
		fmt.Fprintf(b, "    %s\n", name(failed[k]))
	}) + "\ntest result: FAILED.\n"
}

// cargoParallel is a parallel --nocapture run: only the panic names its test.
func cargoParallel(n int, name func(int) string, msg map[int]string) string {
	return fmt.Sprintf("\nrunning %d tests\n", n) + numbered(n, func(b *strings.Builder, i int) {
		if msg[i] == "" {
			fmt.Fprintf(b, "checking %d\nteardown %d\ntest %s ... ok\n", i, i, name(i))
			return
		}
		fmt.Fprintf(b, "\nthread '%s' (22969) panicked at src/lib.rs:251:9:\n%snote: run with `RUST_BACKTRACE=1` environment variable to display a backtrace\ntest %s ... FAILED\n", name(i), msg[i], name(i))
	}) + "\ntest result: FAILED.\n"
}

func pytestLive(n int, name func(int) string, msg map[int]string) string {
	return "collecting ... " + fmt.Sprintf("collected %d items\n\n", n) + numbered(n, func(b *strings.Builder, i int) {
		result := "PASSED"
		if msg[i] != "" {
			result = "FAILED"
		}
		fmt.Fprintf(b, "test_a.py::test_%s checking quantity\n%steardown done\n%s\n", name(i), msg[i], result)
	}) + "\n=================================== FAILURES ===================================\n"
}

// pytestNoTraceback is `--tb=no --no-summary`: only the last line reports the failure.
func pytestNoTraceback(n int, name func(int) string, msg map[int]string) string {
	body, _, _ := strings.Cut(pytestLive(n, name, msg), "\n====")
	return body + fmt.Sprintf("\n======================== %d failed, %d passed in 0.47s =========================\n", len(msg), n-len(msg))
}

// pytestColor is the same run with `--color=yes`.
func pytestColor(n int, name func(int) string, msg map[int]string) string {
	return strings.NewReplacer("\nPASSED\n", "\n\x1b[32mPASSED\x1b[0m\n", "\nFAILED\n", "\n\x1b[31mFAILED\x1b[0m\n",
		"= 1 failed, ", "= \x1b[31m\x1b[1m1 failed\x1b[0m, ").Replace(pytestNoTraceback(n, name, msg))
}

func ctestVerbose(n int, name func(int) string, msg map[int]string) string {
	return numbered(n, func(b *strings.Builder, i int) {
		result := "   Passed"
		if msg[i] != "" {
			result = "***Failed"
		}
		fmt.Fprintf(b, "test %[1]d\n        Start %[1]d: %[2]s\n\n%[1]d: checking\n%[3]s%[1]d: teardown\n%[1]d/%[4]d Test #%[1]d: %[2]s ........%[5]s    0.00 sec\n", i, name(i), msg[i], n, result)
	})
}

// ctestOnFailure is `ctest --output-on-failure`: output follows the status.
func ctestOnFailure(n int, name func(int) string, msg map[int]string) string {
	status := []string{"***Failed", "***Exception: SegFault", "***Timeout", "***Not Run"}
	failed := 0
	return "Test project /tmp/b\n" + numbered(n, func(b *strings.Builder, i int) {
		result, output := "   Passed", ""
		if msg[i] != "" {
			result, output = status[failed%len(status)], "checking\n"+msg[i]+"after\n\n"
			failed++
		}
		fmt.Fprintf(b, "      Start %3[1]d: %[2]s\n%3[1]d/%[3]d Test   #%[1]d: %[2]s ........%[4]s    0.00 sec\n%[5]s", i+1, name(i), n, result, output)
	}) + "\n99% tests passed, 1 tests failed out of 1000\n"
}

// nodeSpec and nodeTAP carry the explanation after the failure marker.
func nodeSpec(n int, name func(int) string, msg map[int]string) string {
	return numbered(n, func(b *strings.Builder, i int) {
		mark := "✔"
		if msg[i] != "" {
			mark = "✖"
		}
		fmt.Fprintf(b, "%s %s (0.096269ms)\n", mark, name(i))
	}) + "ℹ tests 1000\nℹ fail 1\n\n✖ failing tests:\n\n" + numbered(n, func(b *strings.Builder, i int) {
		if msg[i] != "" {
			fmt.Fprintf(b, "test at a.test.js:%d:1\n✖ %s (0.287666ms)\n  Error: boom\n  %s      at Test.run (node:internal/test_runner/test:1402:25)\n\n", i+2, name(i), msg[i])
		}
	}) + numbered(60, func(b *strings.Builder, i int) { fmt.Fprintf(b, "ℹ diagnostic %d\n", i) })
}

func nodeTAP(n int, name func(int) string, msg map[int]string) string {
	return "TAP version 13\n" + numbered(n, func(b *strings.Builder, i int) {
		status, extra := "ok", ""
		if msg[i] != "" {
			status, extra = "not ok", "  error: |-\n    "+msg[i]+"  code: 'ERR_TEST_FAILURE'\n"
		}
		fmt.Fprintf(b, "# Subtest: %[1]s\n%[2]s %[3]d - %[1]s\n  ---\n  duration_ms: 0.286847\n%[4]s  ...\n", name(i), status, i+1, extra)
	}) + fmt.Sprintf("1..%d\n# tests %d\n# fail %d\n", n, n, len(msg))
}

var runners = map[string]runner{
	"go serial": goSerial, "go parallel": goParallel,
	"cargo serial": cargoSerial, "cargo captured": cargoCaptured, "cargo panic": cargoParallel,
	"pytest": pytestLive, "pytest no traceback": pytestNoTraceback, "pytest color": pytestColor,
	"ctest": ctestVerbose, "ctest on failure": ctestOnFailure, "node spec": nodeSpec, "node tap": nodeTAP,
}

func sameName(i int) string { return fmt.Sprintf("case_%04d", i) }

// wordName gives every test a name of its own shape.
func wordName(i int) string {
	return string([]byte{'a' + byte(i/676), 'a' + byte(i/26%26), 'a' + byte(i%26)})
}

func views(t *testing.T, original string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, kind := range []string{"auto", "failing-test"} {
		out[kind] = Compact(kind, original, "idm", "")
		if len(out[kind])*2 > len(original) {
			t.Errorf("%s: weak fold %d -> %d", kind, len(original), len(out[kind]))
		}
	}
	return out
}

func assertKept(t *testing.T, original string, want ...string) {
	t.Helper()
	for kind, out := range views(t, original) {
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: lost %q", kind, w)
			}
		}
	}
}

func TestFailureMessageKept(t *testing.T) {
	const n = 1000
	for label, r := range runners {
		for names, name := range map[string]func(int) string{"same": sameName, "distinct": wordName} {
			for _, at := range []int{30, n / 2, n - 30} {
				t.Run(fmt.Sprintf("%s/%s/%d", label, names, at), func(t *testing.T) {
					assertKept(t, r(n, name, map[int]string{at: failText}), failText, name(at))
				})
			}
		}
	}
}

func TestNestedGoFailureMessageKept(t *testing.T) {
	out := "=== RUN   TestNested\n" + numbered(900, func(b *strings.Builder, i int) {
		g, c := i/30, i%30
		if c == 0 {
			fmt.Fprintf(b, "=== RUN   TestNested/g%d\n", g)
		}
		fmt.Fprintf(b, "=== RUN   TestNested/g%[1]d/c%[2]d\n    a_test.go:36: check %[2]d\n", g, c)
		if c == 29 {
			fmt.Fprintf(b, "=== NAME  TestNested/g%[1]d\n    a_test.go:36: group %[1]d done\n", g)
			if g == 7 {
				b.WriteString("    a_test.go:36: parent got 3 want 4\n")
			}
		}
	}) + "--- FAIL: TestNested (0.02s)\n    --- FAIL: TestNested/g7 (0.00s)\n" +
		numbered(900, func(b *strings.Builder, i int) { fmt.Fprintf(b, "        --- PASS: TestNested/g7/c%d (0.00s)\n", i) }) +
		"FAIL\n"
	// Unrelated passing lines stay as before, so only the message is checked.
	if view := Compact("auto", out, "idm", ""); !strings.Contains(view, "    a_test.go:36: parent got 3 want 4\n") {
		t.Error("lost the parent's message")
	}
}

func TestManyFailuresKeepTheFirstOnesWhole(t *testing.T) {
	msgs := map[int]string{}
	for i := 5; i < 1000; i += 10 {
		msgs[i] = fmt.Sprintf("first %d\nsecond %d\nthird %d\n", i, i, i)
	}
	for label, r := range runners {
		t.Run(label, func(t *testing.T) {
			original := r(1000, wordName, msgs)
			view := Compact("auto", original, "idm", "")
			for i := 5; i < 105; i += 10 {
				for _, line := range strings.SplitAfter(msgs[i], "\n") {
					if !strings.Contains(view, line) {
						t.Errorf("lost %q", line)
					}
				}
			}
		})
	}
}

func TestChattyFailingTestShowsItsEnds(t *testing.T) {
	chatter := numbered(10000, func(b *strings.Builder, i int) { fmt.Fprintf(b, "    a_test.go:5: processing row %d of batch\n", i) })
	for label, r := range map[string]runner{"go": goSerial, "cargo": cargoSerial, "pytest": pytestLive} {
		t.Run(label, func(t *testing.T) {
			original := r(1, sameName, map[int]string{0: chatter})
			// Today's size is that of the same output with no failure marker.
			unmarked := strings.NewReplacer("--- FAIL", "--- PASS", "\nFAILED\n", "\nPASSED\n").Replace(original)
			for kind, view := range views(t, original) {
				if len(view) > len(Compact(kind, unmarked, "idm", ""))+2048 {
					t.Errorf("%s: %d -> %d", kind, len(original), len(view))
				}
				for _, w := range []string{"row 0 of", "row 3 of", "row 9998 of"} {
					if !strings.Contains(view, w) {
						t.Errorf("%s: lost %q", kind, w)
					}
				}
			}
		})
	}
}

// shouldPanic is a parallel --nocapture run with an expected panic in every
// tenth test; the test numbered bad, if any, fails.
func shouldPanic(n, bad int, message string) string {
	result := "ok"
	return fmt.Sprintf("\nrunning %d tests\n", n) + numbered(n, func(b *strings.Builder, i int) {
		panicked := func(text string) {
			fmt.Fprintf(b, "\nthread 't::%s' (22969) panicked at src/lib.rs:2:68:\n%s\n", sameName(i), text)
		}
		switch {
		case i == bad:
			result = "FAILED"
			panicked(message)
			fmt.Fprintf(b, "test t::%s ... FAILED\n", sameName(i))
		case i%10 == 3:
			panicked("bad value\n")
			fmt.Fprintf(b, "test t::%s - should panic ... ok\n", sameName(i))
		case i%10 == 6: // caught by the test itself
			fmt.Fprintf(b, "\nthread '<unnamed>' (22970) panicked at src/lib.rs:3:9:\ncaught\n\ntest t::%s ... ok\n", sameName(i))
		default:
			fmt.Fprintf(b, "checking quantity\ntest t::%s ... ok\n", sameName(i))
		}
	}) + "\ntest result: " + result + ". 1000 passed\n"
}

func TestExpectedPanicsAreNotFailures(t *testing.T) {
	lines := strings.SplitAfter(shouldPanic(1000, -1, ""), "\n")
	mark := make([]bool, len(lines))
	markFailedBlocks(lines, mark)
	if i := slices.Index(mark, true); i >= 0 {
		t.Errorf("passing run: marked %q", lines[i])
	}
	// They must not use up the budget of a later, real failure either.
	run := func(bad int) string {
		lines := strings.SplitAfter(shouldPanic(1000, bad, "prices differ\nitem 7 costs 1000"), "\n")
		mark := make([]bool, len(lines))
		markFailedBlocks(lines, mark)
		var kept strings.Builder
		for i, m := range mark {
			if m {
				kept.WriteString(lines[i])
			}
		}
		return kept.String()
	}
	if kept := run(400); !strings.Contains(kept, "prices differ\nitem 7 costs 1000\n") || strings.Contains(kept, "bad value") {
		t.Errorf("failing run: marked %q", kept)
	}
}

func TestFailedNameIsScopedToItsPackage(t *testing.T) {
	pkg := func(status string) string {
		return "=== RUN   TestSame\n    s_test.go:9: said " + status + "\n--- " + status + ": TestSame (0.00s)\n" + status + "\n" + map[string]string{"PASS": "ok  ", "FAIL": "FAIL"}[status] + "\texample.com/" + status + "\t0.01s\n"
	}
	lines := strings.SplitAfter(pkg("PASS")+pkg("FAIL"), "\n")
	mark := make([]bool, len(lines))
	markFailedBlocks(lines, mark)
	var got []string
	for i, m := range mark {
		if m {
			got = append(got, lines[i])
		}
	}
	want := []string{"=== RUN   TestSame\n", "    s_test.go:9: said FAIL\n"}
	if !slices.Equal(got, want) {
		t.Fatalf("marked %q, want %q", got, want)
	}
}

// Ordinary logs that only look like a runner's output have no runner frame.
func TestMarkerLikeLogTextStartsNoBlock(t *testing.T) {
	logs := map[string]func(i int) string{
		"go":           func(i int) string { return "--- FAIL: x (0.00s)\n    detail row\n" },
		"tap":          func(i int) string { return fmt.Sprintf("not ok %d - expected by test\n  yaml row\n", i) },
		"pytest":       func(i int) string { return fmt.Sprintf("___ section %d ___\napp row\n", i) },
		"pytest start": func(i int) string { return "app.py::load started\nrow\nFAILED\n" },
		"node":         func(i int) string { return fmt.Sprintf("✖ lint rule %d\n  hint\n", i) },
		"cargo":        func(i int) string { return fmt.Sprintf("test demo%d ... running\nsim\nFAILED\n", i) },
		"cargo after":  func(i int) string { return "---- request stdout ----\nbody\nthread 'w' panicked at x\nrow\n" },
		"ctest":        func(i int) string { return "Start 1: job\nrow\nworker ***Failed\n" },
	}
	for label, marker := range logs {
		lines := strings.SplitAfter(numbered(100, func(b *strings.Builder, i int) {
			fmt.Fprintf(b, "checking case %d\nok %d passed\n%s", i, i, marker(i))
		}), "\n")
		mark := make([]bool, len(lines))
		markFailedBlocks(lines, mark)
		if i := slices.Index(mark, true); i >= 0 {
			t.Errorf("%s: marked %q", label, lines[i])
		}
	}
}

// The hashes are of the views built before failed tests' lines were kept:
// output without a failure marker must not change by a byte.
func TestViewsWithoutFailureAreUnchanged(t *testing.T) {
	golden := map[string]string{
		"auto/cargo":                           "8f123b790e17f5b5e46e40eed4bdce2a017704d9a13ad8d5475a7b566c29e9f0",
		"auto/go":                              "f3e22c215800d4ac2a976fce7f9872d4313ad9385b78dbff85982dde7c305925",
		"auto/log with scattered unique lines": "1a426ecf08138f9e14bc168ddde7291c791246edabdbeaa9821e442bc5f46980",
		"auto/node":                            "2121076cf592ed8afc7ec92d8d6aa356a55962cb49ca223553d6c184108f91c5",
		"auto/pytest":                          "436a1acac364a7a2803af5fc84c3579fa1927e2954f5c28ebd04d92ef0199fdc",
		"failing-test/cargo":                   "8f123b790e17f5b5e46e40eed4bdce2a017704d9a13ad8d5475a7b566c29e9f0",
		"failing-test/go":                      "f3e22c215800d4ac2a976fce7f9872d4313ad9385b78dbff85982dde7c305925",
		"failing-test/log with scattered unique lines": "1a426ecf08138f9e14bc168ddde7291c791246edabdbeaa9821e442bc5f46980",
		"failing-test/node":                            "2121076cf592ed8afc7ec92d8d6aa356a55962cb49ca223553d6c184108f91c5",
		"failing-test/pytest":                          "436a1acac364a7a2803af5fc84c3579fa1927e2954f5c28ebd04d92ef0199fdc",
	}
	for name, original := range failureFree() {
		for _, kind := range []string{"auto", "failing-test"} {
			sum := fmt.Sprintf("%x", sha256.Sum256([]byte(Compact(kind, original, "idm", ""))))
			if key := kind + "/" + name; sum != golden[key] {
				t.Errorf("%s: view changed", key)
			}
		}
	}
}
