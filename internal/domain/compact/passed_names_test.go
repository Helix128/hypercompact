package compact

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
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
				if (got != unmarked) != want[i] {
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

// Real runners' layouts of many tests, one of them failing and, with skip, one
// in nine skipped. A log line is printed inside every 97th test.
var suites = map[string]func(skip bool) (string, []string, []string){}

const suiteSize, suiteBad = 500, 250

func suite(name string, head, tail string, each func(b *strings.Builder, i int, test, status, log string) (visible []string)) {
	suites[name] = func(skip bool) (string, []string, []string) {
		var keep, passed []string
		body := numbered(suiteSize, func(b *strings.Builder, i int) {
			test, status, log := fmt.Sprintf("case_%04d_x", i), "pass", ""
			switch {
			case i == suiteBad:
				status = "fail"
			case skip && i%9 == 4:
				status = "skip"
			case i%97 == 5:
				log = fmt.Sprintf("connected to host db-node-%d-zz", i)
				keep = append(keep, log)
			}
			if status == "pass" {
				passed = append(passed, test)
			}
			keep = append(keep, each(b, i, test, status, log)...)
		})
		return head + body + tail, keep, passed
	}
}

func init() {
	goTest := func(b *strings.Builder, indent, test, status, log string) []string {
		if log != "" {
			fmt.Fprintf(b, "    a_test.go:9: %s\n", log)
		}
		switch status {
		case "fail":
			fmt.Fprintf(b, "    a_test.go:7: BOOM-MESSAGE\n%s--- FAIL: %s (0.00s)\n", indent, test)
			return []string{"BOOM-MESSAGE", "--- FAIL: " + test}
		case "skip":
			fmt.Fprintf(b, "    a_test.go:8: no db for %s\n%s--- SKIP: %s (0.00s)\n", test, indent, test)
			return []string{"no db for " + test, "--- SKIP: " + test}
		}
		fmt.Fprintf(b, "%s--- PASS: %s (0.00s)\n", indent, test)
		return nil
	}
	suite("go serial", "", "FAIL\nFAIL\texample.com/app\t0.080s\nFAIL\n", func(b *strings.Builder, _ int, test, status, log string) []string {
		fmt.Fprintf(b, "=== RUN   %s\n", test)
		return goTest(b, "", test, status, log)
	})
	suite("go nested", "=== RUN   TestAll\n", "--- FAIL: TestAll (0.02s)\nFAIL\nFAIL\texample.com/app\t0.080s\nFAIL\n", func(b *strings.Builder, _ int, test, status, log string) []string {
		fmt.Fprintf(b, "=== RUN   TestAll/%s\n", test)
		return goTest(b, "    ", "TestAll/"+test, status, log)
	})
	suite("go parallel", "", "FAIL\nFAIL\texample.com/app\t0.080s\nFAIL\n", func(b *strings.Builder, _ int, test, status, log string) []string {
		fmt.Fprintf(b, "=== RUN   %[1]s\n=== PAUSE %[1]s\n=== CONT  %[1]s\n", test)
		return goTest(b, "", test, status, log)
	})
	suite("cargo", "\nrunning 500 tests\n", "\nfailures:\n\n---- case_0250_x stdout ----\nBOOM-MESSAGE\n\ntest result: FAILED.\n", func(b *strings.Builder, _ int, test, status, log string) []string {
		if log != "" {
			b.WriteString(log + "\n")
		}
		result := map[string]string{"pass": "ok", "fail": "FAILED", "skip": "ignored, needs a db"}[status]
		fmt.Fprintf(b, "test %s ... %s\n", test, result)
		if status == "pass" {
			return nil
		}
		return []string{"test " + test + " ... " + result}
	})
	suite("node spec", "", "ℹ tests 500\nℹ fail 1\n\n✖ failing tests:\n\ntest at a.test.js:3:1\n✖ case_0250_x (0.28ms)\n  Error: BOOM-MESSAGE\n", func(b *strings.Builder, _ int, test, status, log string) []string {
		if log != "" {
			b.WriteString(log + "\n")
		}
		line := map[string]string{"pass": "✔ %s (0.096269ms)", "fail": "✖ %s (0.287666ms)", "skip": "﹣ %s (0.05ms) # SKIP"}[status]
		line = fmt.Sprintf(line, test)
		b.WriteString(line + "\n")
		if status == "pass" {
			return nil
		}
		return []string{line}
	})
	suite("node tap", "TAP version 13\n", "1..500\n# tests 500\n# fail 1\n", func(b *strings.Builder, i int, test, status, log string) []string {
		if log != "" {
			b.WriteString("# " + log + "\n")
		}
		result, extra := "ok", ""
		switch status {
		case "fail":
			result, extra = "not ok", "  error: 'BOOM-MESSAGE'\n"
		case "skip":
			extra = ""
		}
		line := fmt.Sprintf("%s %d - %s", result, i+1, test)
		if status == "skip" {
			line += " # SKIP"
		}
		fmt.Fprintf(b, "# Subtest: %s\n%s\n  ---\n  duration_ms: 0.286847\n  type: 'test'\n%s  ...\n", test, line, extra)
		if status == "pass" {
			return nil
		}
		return []string{line}
	})
	suite("pytest", "collecting ... collected 500 items\n\n", "=================================== FAILURES ===================================\nBOOM-MESSAGE\n========================= 1 failed, 499 passed in 0.47s =========================\n", func(b *strings.Builder, i int, test, status, log string) []string {
		result := map[string]string{"pass": "PASSED", "fail": "FAILED", "skip": "SKIPPED (no database)"}[status]
		if log != "" {
			// pytest -s: what the test prints follows its name.
			fmt.Fprintf(b, "a.py::%s %s\nPASSED\n", test, log)
			return nil
		}
		line := fmt.Sprintf("a.py::%s %s [%3d%%]", test, result, (i+1)*100/suiteSize)
		b.WriteString(line + "\n")
		if status == "pass" {
			return nil
		}
		return []string{line}
	})
	suite("ctest", "Test project /tmp/b\n", "\n99% tests passed, 1 tests failed out of 500\n", func(b *strings.Builder, i int, test, status, log string) []string {
		result := map[string]string{"pass": "   Passed", "fail": "***Failed", "skip": "***Skipped"}[status]
		line := fmt.Sprintf("%3d/500 Test #%3d: %s ........%s    0.00 sec", i+1, i+1, test, result)
		fmt.Fprintf(b, "      Start %3d: %s\n%s\n", i+1, test, line)
		if status == "fail" {
			b.WriteString("BOOM-MESSAGE\n")
			return []string{line, "BOOM-MESSAGE"}
		}
		if status == "pass" {
			return nil
		}
		return []string{line}
	})
}

// outsideEdges is the view without the first and last 40 lines of the original,
// which a view of a long output may keep.
func outsideEdges(view, original string) string {
	lines := strings.SplitAfter(original, "\n")
	for _, l := range append(append([]string{}, lines[:40]...), lines[len(lines)-41:]...) {
		if strings.TrimSpace(l) != "" {
			view = strings.Replace(view, l, "", 1)
		}
	}
	return view
}

// withoutShortBlocks drops the runs of passed lines that a marker would not
// shorten.
func withoutShortBlocks(view, original string) string {
	lines := strings.SplitAfter(original, "\n")
	passed := passedLines(lines)
	for i := 0; i < len(lines); i++ {
		if passed[i] != wholePassed {
			continue
		}
		end, marker := passedBlock(lines, passed, i, "idm", "hypercomp show")
		if marker == "" {
			view = strings.Replace(view, strings.Join(lines[i:end], ""), "", 1)
		}
		i = end - 1
	}
	return view
}

func TestPassedBlocksAreLeftOutWhole(t *testing.T) {
	marker := regexp.MustCompile(`omitted (\d+) passing test lines \(original lines (\d+)-(\d+)\); recover: hypercomp show idm --lines (\d+):(\d+)\]`)
	for name, render := range suites {
		for _, skip := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/skips=%v", name, skip), func(t *testing.T) {
				original, keep, passed := render(skip)
				for _, kind := range []string{"auto", "failing-test"} {
					view := Compact(kind, original, "idm", "")
					for _, want := range keep {
						// Views of earlier releases omit some of these in
						// very long outputs that fold to head and tail.
						head := strings.Contains(view, " lines (original lines ") && !strings.Contains(want, "BOOM") && !strings.Contains(want, "FAIL")
						if !strings.Contains(view, want) && !head {
							t.Fatalf("%s: lost %q", kind, want)
						}
					}
					seen, rest := 0, withoutShortBlocks(outsideEdges(view, original), original)
					for _, test := range passed {
						// A name on a line with the test's own output stays.
						if strings.Contains(rest, test) && !strings.Contains(rest, test+" connected") {
							seen++
						}
					}
					if seen > 0 {
						t.Errorf("%s: %d passed names in view", kind, seen)
					}
					lines := strings.SplitAfter(original, "\n")
					for _, m := range marker.FindAllStringSubmatch(view, -1) {
						n, _ := strconv.Atoi(m[1])
						from, _ := strconv.Atoi(m[2])
						to, _ := strconv.Atoi(m[3])
						if m[2] != m[4] || m[3] != m[5] || n > to-from+1 || strings.Contains(strings.Join(lines[from-1:to], ""), "BOOM") {
							t.Fatalf("%s: bad marker %q", kind, m[0])
						}
					}
				}
			})
		}
	}
}

// The head and tail view writes short gaps out; four passed lines between two
// kept ones are still longer than a marker.
func TestShortGapOfPassedLinesIsMarked(t *testing.T) {
	passed := func(from, n int) string {
		return numbered(n, func(b *strings.Builder, i int) {
			fmt.Fprintf(b, "a.py::test_of_the_total_for_quantity_%04d PASSED [ 10%%]\n", from+i)
		})
	}
	noise := numbered(300, func(b *strings.Builder, i int) { fmt.Fprintf(b, "note %d of %s\n", i, sameName(i*7)) })
	original := noise + "error: first\nx\n" + passed(100, 4) + "y\nerror: second\n" + noise +
		"=================================== FAILURES ===================================\n" + noise
	view := Compact("auto", original, "idm", "")
	if !strings.Contains(view, "omitted 4 passing test lines") || strings.Contains(view, "quantity_0101") || !strings.Contains(view, "error: second") {
		t.Fatalf("%q", view)
	}
}

// Lines that only start like a result line keep their names.
// Only a line that is nothing but a passed test's can be left out in a block.
func TestPassedLineGrades(t *testing.T) {
	lines := []string{
		"running 4 tests", "test a ... ok", "test b ... ignored", "test c ... printing host-1", "ok",
		"test d ... ok (host-2 answered)", "test e ... FAILED", "test result: FAILED.",
	}
	want := []uint8{unmarked, wholePassed, unlisted, unlisted, unmarked, unmarked, unmarked, unmarked}
	if got := passedLines(lines); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestResultLookalikesKeepTheirNames(t *testing.T) {
	for _, format := range []string{
		"--- SKIP: host-%04d-zq unreachable, giving up\n",
		"    --- PASS: host-%04d-zq answered health check\n",
	} {
		logs := numbered(60, func(b *strings.Builder, i int) { fmt.Fprintf(b, format, i) })
		original := "=== RUN   TestA\n" + logs + "--- FAIL: TestA (0.00s)\nFAIL\nFAIL\tp\t0.1s\n"
		for _, kind := range []string{"auto", "failing-test"} {
			view := Compact(kind, original, "idm", "")
			for i := range 60 {
				if host := fmt.Sprintf("host-%04d-zq", i); !strings.Contains(view, host) {
					t.Fatalf("%s: lost %s of %q", kind, host, format)
				}
			}
		}
	}
}
