package compact

import (
	"fmt"
	"strings"
	"testing"
)

// Synthetic outputs shared by the fold tests and the ratio report.

func fxTimestampLog(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "2026-12-09T10:00:%02d.%03dZ INFO request %d served in %dms\n", i%60, i%1000, i, 10+i%7)
	}
	b.WriteString("2026-12-09T10:05:00.000Z ERROR upstream refused connection to 10.0.0.7:5432\n")
	return b.String()
}

func fxGoErrorNames(n int) string {
	names := []string{"TestErrorPath_%03d", "TestFailover_%03d", "TestPlain_%03d"}
	var b strings.Builder
	for i := 0; i < n; i++ {
		name := fmt.Sprintf(names[i%3], i)
		fmt.Fprintf(&b, "=== RUN   %s\n--- PASS: %s (0.00s)\n", name, name)
	}
	b.WriteString("PASS\nok  \texample.com/pkg\t0.5s\n")
	return b.String()
}

func fxGCC(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "src/mod%d.c:%d:%d: error: 'sym%d' undeclared (first use in this function)\n", i%5, 10+i, 3+i%9, i)
	}
	b.WriteString("make: *** [all] Error 1\n")
	return b.String()
}

func fxTSC(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "src/app%d.ts(%d,%d): error TS2322: Type 'string' is not assignable to type 'number'.\n", i%4, 10+i, 5+i%7)
	}
	return b.String()
}

func fxPanicDump(n int) string {
	var b strings.Builder
	b.WriteString("panic: runtime error: index out of range [5] with length 3\n\ngoroutine 1 [running]:\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "example.com/pkg/mod%d.Handle(0xc000%06x, 0x%x)\n\t/src/pkg/mod%d/handle.go:%d +0x%x\n", i, 0x1000+i*16, i, i, 40+i, 0x20+i)
	}
	return b.String()
}

func fxLsLa(n int) string {
	var b strings.Builder
	b.WriteString("total 1234\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "-rw-r--r-- 1 user user %5d Jan  1 10:%02d report_%03d_final.csv\n", 100+i*3, i%60, i)
	}
	return b.String()
}

func fxPS(n int) string {
	var b strings.Builder
	b.WriteString("USER       PID %CPU %MEM    VSZ   RSS TTY      STAT START   TIME COMMAND\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "app      %5d  0.%d  1.%d 123456 %5d ?        Ss   10:00   0:0%d worker-%d --port %d\n", 1000+i*7, i%10, i%10, 20000+i, i%10, i, 8000+i)
	}
	return b.String()
}

func fxPods(n int) string {
	var b strings.Builder
	b.WriteString("NAME                          READY   STATUS    RESTARTS   AGE\n")
	for i := 0; i < n; i++ {
		restarts := 0
		if i == n/2 {
			restarts = 7
		}
		fmt.Fprintf(&b, "api-%08x-x%dk%d   1/1     Running   %d          %dd\n", 0xabc12345+i*977, i%7, i%9, restarts, 1+i%30)
	}
	return b.String()
}

type fixture struct {
	name, kind, text string
	must             []string // substrings that must stay in the view
}

func fixtures() []fixture {
	return []fixture{
		{"ts-log/exit1", "failing-test", fxTimestampLog(400), []string{"ERROR upstream refused connection to 10.0.0.7:5432"}},
		{"ts-log/auto", "auto", fxTimestampLog(400), []string{"ERROR upstream refused connection to 10.0.0.7:5432"}},
		{"go-errnames/auto", "auto", fxGoErrorNames(150), nil},
		{"go-errnames/exit1", "failing-test", fxGoErrorNames(150), nil},
		{"gcc/exit1", "failing-test", fxGCC(100), []string{"'sym0' undeclared", "'sym99' undeclared", "src/mod4.c:"}},
		{"tsc/exit1", "failing-test", fxTSC(200), []string{"src/app3.ts(209,"}},
		{"panic/exit1", "failing-test", fxPanicDump(100), []string{"panic: runtime error: index out of range [5] with length 3"}},
		{"ls-la/auto", "auto", fxLsLa(300), []string{"report_150_final.csv"}},
		{"ps-aux/auto", "auto", fxPS(150), []string{"worker-75"}},
		{"kubectl-pods/auto", "auto", fxPods(120), []string{"x4k3", "api-"}},
	}
}

// TestRatioReport logs after/before byte ratios; run with -v to read them.
func TestRatioReport(t *testing.T) {
	for _, f := range fixtures() {
		v := Compact(f.kind, f.text, fuzzID, "")
		t.Logf("RATIO %-20s %6d -> %6d  %.3f", f.name, len(f.text), len(v), float64(len(v))/float64(len(f.text)))
	}
}

func TestTimestampLogNotRoutedToSearch(t *testing.T) {
	for _, text := range []string{fxTimestampLog(300), strings.ReplaceAll(fxTimestampLog(300), "2026-12-09T", "")} {
		out := Compact("auto", text, fuzzID, "")
		if strings.Contains(out, "grep hits") {
			t.Fatalf("log mis-routed to search fold:\n%.300s", out)
		}
		if len(out)*5 > len(text) {
			t.Fatalf("log ratio too weak: %d -> %d", len(text), len(out))
		}
		if !strings.Contains(out, "ERROR upstream refused connection to 10.0.0.7:5432") {
			t.Fatal("ERROR line lost")
		}
	}
}

func TestRealGrepStillGrouped(t *testing.T) {
	text := repeatLines("internal/domain/compact/file%d.go:%d: match here\n", 300)
	if out := Compact("auto", text, fuzzID, ""); !strings.Contains(out, "grep hits") {
		t.Fatalf("grep output no longer folded: %.200s", out)
	}
}

// Collapsing similar lines must keep file names, PIDs and pod names visible.
func TestSimilarCollapseKeepsUniqueIdentifiers(t *testing.T) {
	cases := []struct {
		name, text string
		keys       func(i int) []string
		n          int
	}{
		{"ls", fxLsLa(300), func(i int) []string { return []string{fmt.Sprintf("report_%03d_final.csv", i)} }, 300},
		{"ps", fxPS(150), func(i int) []string { return []string{fmt.Sprintf("worker-%d", i), fmt.Sprint(1000 + i*7)} }, 150},
		{"pods", fxPods(120), func(i int) []string { return []string{fmt.Sprintf("api-%08x-x%dk%d", 0xabc12345+i*977, i%7, i%9)} }, 120},
	}
	for _, c := range cases {
		out := Compact("auto", c.text, fuzzID, "")
		if len(out) >= len(c.text)/2 {
			t.Errorf("%s: not compacted (%d -> %d)", c.name, len(c.text), len(out))
		}
		for i := 0; i < c.n; i++ {
			for _, k := range c.keys(i) {
				if !strings.Contains(out, k) {
					t.Fatalf("%s: identifier %q dropped from view", c.name, k)
				}
			}
		}
		if !strings.Contains(out, "omitted") || !recoverPtr.MatchString(out) {
			t.Errorf("%s: missing omitted marker/pointer", c.name)
		}
	}
}

func TestUniqueKeysIgnoreTimestampsAndCounters(t *testing.T) {
	out := Compact("auto", fxTimestampLog(400), fuzzID, "")
	if strings.Contains(out, "~ ") {
		t.Fatalf("timestamps/counters listed as identifiers:\n%.400s", out)
	}
}
