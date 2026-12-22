package compact

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"strings"
	"testing"
)

// pytestVerbose is plain `pytest -v`: name and status share a line.
func pytestVerbose(n int, name func(int) string, msg map[int]string) string {
	return "collecting ... " + fmt.Sprintf("collected %d items\n\n", n) + numbered(n, func(b *strings.Builder, i int) {
		result := []string{"PASSED", "PASSED", "PASSED", "SKIPPED (no database)"}[i%4]
		if msg[i] != "" {
			result = "FAILED"
		}
		fmt.Fprintf(b, "test_a.py::test_%s %s [%3d%%]\n", name(i), result, (i+1)*100/n)
	}) + "\n=================================== FAILURES ===================================\n" +
		"______________________________ test_it ______________________________\n" + msg[n/2] +
		fmt.Sprintf("======================== 1 failed, %d passed in 0.47s =========================\n", n-1)
}

// withSkips marks every third passed test as skipped, in the runner's own words.
func withSkips(render runner, from, to string) runner {
	return func(n int, name func(int) string, msg map[int]string) string {
		lines := strings.SplitAfter(render(n, name, msg), "\n")
		seen := 0
		for i, l := range lines {
			if strings.Contains(l, from) {
				if seen++; seen%3 == 0 {
					lines[i] = strings.Replace(l, from, to, 1)
				}
			}
		}
		return strings.Join(lines, "")
	}
}

func shortName(i int) string { return fmt.Sprintf("case_%04d", i) }

// Result blocks without a log line between them, which fold as similar lines.
var resultBlocks = map[string]runner{
	"go block": func(n int, name func(int) string, msg map[int]string) string {
		each := func(format string) string {
			return numbered(n, func(b *strings.Builder, i int) { fmt.Fprintf(b, format, name(i)) })
		}
		return each("=== RUN   %s\n=== PAUSE %[1]s\n") + numbered(n, func(b *strings.Builder, i int) {
			status := "PASS"
			if msg[i] != "" {
				status = "FAIL"
				fmt.Fprintf(b, "=== CONT  %s\n%s", name(i), msg[i])
			}
			fmt.Fprintf(b, "--- %s: %s (0.00s)\n", status, name(i))
		}) + "FAIL\nFAIL\texample.com/app\t0.080s\n"
	},
	"cargo doc tests": func(n int, name func(int) string, msg map[int]string) string {
		return fmt.Sprintf("\nrunning %d tests\n", n) + numbered(n, func(b *strings.Builder, i int) {
			result := []string{"ok", "ignored, needs a network"}[i%2]
			if msg[i] != "" {
				result = "FAILED"
			}
			fmt.Fprintf(b, "test src/lib.rs - %s (line 7) ... %s\n", name(i), result)
		}) + "\nfailures:\n\n---- src/lib.rs - " + name(n/2) + " (line 7) stdout ----\n" + msg[n/2] + "\ntest result: FAILED.\n"
	},
	"pytest skips": func(n int, name func(int) string, msg map[int]string) string {
		return numbered(n, func(b *strings.Builder, i int) {
			result := "SKIPPED (requires a running database server)"
			if msg[i] != "" {
				result = "FAILED"
			}
			fmt.Fprintf(b, "a.py::%s %s [%3d%%]\n", name(i), result, (i+1)*100/n)
		}) + "=================================== FAILURES ===================================\n" + msg[n/2] +
			"======================== 1 failed, 599 skipped in 0.47s ========================\n"
	},
	"ctest parallel": func(n int, name func(int) string, msg map[int]string) string {
		return numbered(n, func(b *strings.Builder, i int) { fmt.Fprintf(b, "      Start %4d: %s\n", i+1, name(i)) }) +
			numbered(n, func(b *strings.Builder, i int) {
				result, output := "   Passed", ""
				if msg[i] != "" {
					result, output = "***Failed", msg[i]
				}
				fmt.Fprintf(b, "%4[1]d/%[2]d Test #%[1]d: %[3]s ...........................%[4]s    0.00 sec\n%[5]s", i+1, n, name(i), result, output)
			}) + "\n99% tests passed, 1 tests failed out of 600\n"
	},
	"node spec skips": withSkips(nodeSpec, "✔ ", "﹣ "),
}

func TestPassedNamesAreNotListed(t *testing.T) {
	const n, bad = 600, 300
	all := map[string]runner{"pytest verbose": pytestVerbose}
	maps.Copy(all, runners)
	maps.Copy(all, resultBlocks)
	for runnerName, render := range all {
		t.Run(runnerName, func(t *testing.T) {
			original := render(n, shortName, map[int]string{bad: failText})
			for _, kind := range []string{"auto", "failing-test"} {
				out := Compact(kind, original, "idm", "")
				if !strings.Contains(out, shortName(bad)) && runnerName != "cargo panic" || !strings.Contains(out, failText) {
					t.Errorf("%s: lost the failure", kind)
				}
				for _, l := range strings.Split(out, "\n") {
					if strings.HasPrefix(l, "~ ") && strings.Contains(l, "case_") && !strings.Contains(l, shortName(bad)) {
						t.Fatalf("%s: listed %q", kind, l)
					}
				}
			}
		})
	}
}

func TestPassedLines(t *testing.T) {
	// A leading + marks a line that names a passed or skipped test.
	for name, text := range map[string]string{
		"go": "+=== RUN   TestA\n=== RUN   TestB\n+=== PAUSE TestC\n=== CONT  TestD\n    log\n+    --- PASS: TestA (0.00s)\n--- FAIL: TestB (0.00s)\n+--- SKIP: TestC (0.00s)\nFAIL\nFAIL\tp\t0.1s\n" +
			"=== RUN   TestA\n--- FAIL: TestA (0.00s)\nFAIL\n",
		"cargo":     "running 6 tests\n+test a ... ok\n+test b ... ignored, slow\n+test c ... checking\nok\ntest d ... connecting ok\ntest e ... checking\nok\nFAILED\ntest f ... checking\nstatus ok\n\nfailures:\nok\ntest result: FAILED.\n",
		"pytest":    "+a.py::a PASSED [ 10%]\n+a.py::b SKIPPED (no db) [ 20%]\n+a.py::c checking\n\x1b[32mPASSED\x1b[0m\na.py::d checking PASSED\nFAILED\na.py::e checking\n=== FAILURES ===\nPASSED\n= 1 failed in 1s =\n",
		"node spec": "+▶ suite\n+  ✔ a (0.1ms)\n+  ﹣ b (0.1ms) # SKIP\n  ✖ c (0.1ms)\n+✔ suite (0.3ms)\n▶ other\nℹ fail 1\n",
		"node tap":  "TAP version 13\n+# Subtest: a\n+ok 1 - a\n# Subtest: b\nnot ok 2 - b\n+# Subtest: c\n+ok 3 - c # SKIP\n# Subtest: d\n1..3\n# fail 1\n",
		"ctest":     "+      Start  1: a\n+1/4 Test #1: a ....   Passed    0.00 sec\n      Start  2: b\n2/4 Test #2: b ....***Failed    0.00 sec\n+      Start  3: c\n+3/4 Test #3: c ....***Skipped   0.00 sec\n      Start  4: d\n",
	} {
		t.Run(name, func(t *testing.T) {
			var lines []string
			var want []bool
			for _, l := range strings.SplitAfter(text, "\n") {
				rest, passed := strings.CutPrefix(l, "+")
				lines, want = append(lines, rest), append(want, passed)
			}
			for i, got := range passedLines(lines) {
				if got != want[i] {
					t.Errorf("%q: passed=%v", lines[i], got)
				}
			}
		})
	}
}

// Left-out lines that are not a passed test keep their unique names.
func TestOtherLinesKeepTheirNames(t *testing.T) {
	pods := numbered(40, func(b *strings.Builder, i int) { fmt.Fprintf(b, "pod web-%d-x is ready to serve traffic\n", i) })
	for name, original := range map[string]string{
		"go log":          goSerial(50, sameName, map[int]string{3: failText + pods}),
		"cargo log":       "\nrunning 1 tests\n" + pods + "test a ... FAILED\n\ntest result: FAILED.\n",
		"cargo unsettled": "\nrunning 41 tests\n" + numbered(40, func(b *strings.Builder, i int) { fmt.Fprintf(b, "test case_%04d ... connecting ok\n", i) }) + "test a ... FAILED\n\ntest result: FAILED.\n",
	} {
		t.Run(name, func(t *testing.T) {
			// The pods are outside the failing test's block in go.
			if name == "go log" {
				original = "=== RUN   TestZ\n" + pods + "--- PASS: TestZ (0.00s)\n" + goSerial(50, sameName, map[int]string{3: failText})
			}
			out := Compact("auto", original, "idm", "")
			want := "web-20-x"
			if name == "cargo unsettled" {
				want = "case_0020"
			}
			if !strings.Contains(out, "omitted") || !strings.Contains(out, want) {
				t.Fatalf("lost %s: %q", want, out)
			}
		})
	}
}

// These are not test runs, so their views are the ones of earlier releases.
func TestLookalikesAreUnchanged(t *testing.T) {
	rows := func(format string) string {
		return numbered(300, func(b *strings.Builder, i int) { fmt.Fprintf(b, format, sameName(i)) })
	}
	golden := map[string]string{
		"go like":    "ee13fd800e0d1803afe3984c0b5188af1721bafd6400c12cda662b720fecff28",
		"ctest like": "4f570aa18a097a07972e902251661ba8321351a36c4d5b7615e2f315e2efe89b",
		"kubectl":    "96e1d40eba7e9a8ef16cfa1cc70622e6306fef3ad1748968058431a98d3859f8",
		"ps":         "516fde9c81f357357edd0c9902ad5274f18e4f03f4884811725d7c780bd18cbf",
		"log":        "7c83227fa0362a734850936b72353950bd9b8495347966d017ba9e27db53925d",
		"cargo like": "1e8eb038b97ed1d0d848214fccc8e456ab4ced51e10ae8d380f8d6ad5d620ba7",
		"node like":  "97ea22a2f0ea8bcb8921f51f4d789f22e9d886f9029b9112babc806e34edeace",
	}
	for name, original := range map[string]string{
		"kubectl":    "NAME READY STATUS RESTARTS AGE\n" + rows("%s 1/1 Running 0 5d\n"),
		"ps":         "USER PID %CPU COMMAND\n" + rows("root 1 0.0 %s\n"),
		"log":        rows("request %s ok\n") + "1 failed\n",
		"cargo like": rows("test %s ... ok\n") + "FAILED\n",
		"node like":  rows("✔ %s (1.5ms)\n"),
		"go like":    rows("--- PASS: %s (0.00s)\n"),
		"ctest like": rows("      Start  1: %s\n"),
	} {
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(Compact("auto", original, "idm", ""))))
		if sum != golden[name] {
			t.Errorf("%q: %q,", name, sum)
		}
	}
}
