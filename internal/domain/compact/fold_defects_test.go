package compact

import (
	"fmt"
	"strings"
	"testing"
)

func TestWebFoldNeverPointerless(t *testing.T) {
	orig := strings.Repeat("\n", 11) + "0"
	for _, kind := range []string{"web", "auto", ""} {
		view := Compact(kind, orig, fuzzID, "")
		checkRecoverable(t, "Compact", kind, orig, view)
	}
	if compactEnough(strings.Repeat("x", 4000), "short") {
		t.Fatal("compactEnough accepted a pointerless view")
	}
	// Blank collapse in a big output keeps compacting, now with a pointer.
	big := "a\n" + strings.Repeat("\n", 3000) + "b\n"
	v := Compact("web", big, fuzzID, "")
	if v == big || !strings.Contains(v, "recover: hypercomp show "+fuzzID) {
		t.Fatalf("big blank run not folded with pointer: %q", v)
	}
	checkRecoverable(t, "Compact", "web", big, v)
}

func gcc2(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "src/mod%d.c:%d:7: error: expected ';' before 'return'\n   %d |     int v%d = compute(a, b, c)\n      |                                ^\n      |                                ;\n", i%5, 10+i, 10+i, i)
	}
	return b.String() + "make: *** [all] Error 1\n"
}

func tsc2(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "src/app%d.ts(%d,5): error TS2322: Type 'string' is not assignable to type 'number'.\n  The expected type comes from property 'count' which is declared here on type 'Props'\n", i%4, 10+i)
	}
	return b.String()
}

func rustc2(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "error[E0308]: mismatched types\n --> src/lib%d.rs:%d:18\n  |\n%d |     let x: u32 = \"a\";\n  |            ---   ^^^ expected `u32`, found `&str`\n  |            |\n  |            expected due to this\n\n", i%3, 10+i, 10+i)
	}
	return b.String() + "error: could not compile `demo` due to 40 previous errors\n"
}

func goPanicDeep(n int) string {
	var b strings.Builder
	b.WriteString("panic: runtime error: index out of range [5] with length 3\n\ngoroutine 1 [running]:\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "example.com/pkg/mod%d.Handle(0xc000%06x, 0x%x)\n\t/src/pkg/mod%d/handle.go:%d +0x%x\n", i, 0x1000+i*16, i, i, 40+i, 0x20+i)
	}
	b.WriteString("exit status 2\n")
	return b.String()
}

func TestFoldCompilerAndPanicDiagnostics(t *testing.T) {
	cases := []struct {
		name, text string
		keep       []string
		gone       []string
	}{
		{"gcc", gcc2(40), []string{"src/mod0.c:10:7: error: expected ';'", "src/mod4.c:49:7: error", "make: *** [all] Error 1", "40 errors"}, []string{"int v3 = compute"}},
		{"tsc", tsc2(60), []string{"src/app0.ts(10,5): error TS2322", "src/app3.ts(69,5): error TS2322", "60 errors", "which is declared here on type"}, nil},
		{"rustc", rustc2(40), []string{"error[E0308]: mismatched types", "--> src/lib0.rs:10:18", "--> src/lib0.rs:49:18", "could not compile `demo`", "41 errors"}, []string{"expected due to this"}},
		{"panic", goPanicDeep(80), []string{"panic: runtime error: index out of range [5] with length 3", "goroutine 1 [running]:", "mod0.Handle", "mod2.Handle", "exit status 2", "77 stack frames"}, []string{"mod3.Handle", "mod79.Handle"}},
	}
	for _, c := range cases {
		for _, kind := range []string{"failing-test", "auto"} {
			view := Compact(kind, c.text, fuzzID, "")
			if len(view)*10 > len(c.text)*6 {
				t.Errorf("%s/%s: not folded enough: %d -> %d\n%s", c.name, kind, len(c.text), len(view), view)
				continue
			}
			for _, k := range c.keep {
				if !strings.Contains(view, k) {
					t.Errorf("%s/%s: view lost %q\n%s", c.name, kind, k, view)
				}
			}
			for _, g := range c.gone {
				if strings.Contains(view, g) {
					t.Errorf("%s/%s: view still has %q", c.name, kind, g)
				}
			}
			checkRecoverable(t, c.name, kind, c.text, view)
		}
	}
}

func TestGenericFoldKeepsStateAndPodRows(t *testing.T) {
	// Runs of same-shape rows are exactly what the similar-line collapse
	// eats, so every row of each unhealthy run must survive verbatim.
	var b strings.Builder
	for _, stat := range []string{"Ss", "Z", "D", "T", "Ss"} {
		for i := 0; i < 12; i++ {
			b.WriteString(psRowF("app", 1000+i, 0.1, 0.4, stat, "worker --id 1") + "\n")
		}
	}
	for _, status := range []string{"Running", "CrashLoopBackOff", "Evicted", "Error", "Running"} {
		for i := 0; i < 12; i++ {
			fmt.Fprintf(&b, "api-%d   1/1   %s   0   5d\n", 700000+i, status)
		}
	}
	text := b.String()
	view := foldGeneric(text, fuzzID, defaultRecoverCmd)
	if view == text {
		t.Fatal("not folded")
	}
	n := 0
	for _, row := range strings.Split(text, "\n") {
		if protectedRow.MatchString(row) {
			n++
			if !strings.Contains(view, row+"\n") {
				t.Errorf("protected row dropped: %q", row)
			}
		}
	}
	if n != 72 {
		t.Fatalf("expected 72 protected rows, matched %d", n)
	}
	checkRecoverable(t, "foldGeneric", "auto", text, view)
}

func TestListingPSCommandNamedSmallIsDistinct(t *testing.T) {
	var b strings.Builder
	b.WriteString(psHdr)
	for i := 0; i < 5; i++ {
		b.WriteString(psRowF("app", 100+i, 0.1, 0.4, "Ss", "small") + "\n")
	}
	for i := 0; i < 20; i++ {
		b.WriteString(psRowF("app", 200+i, 0.1, 0.4, "Ss", fmt.Sprintf("rare%d", i%2+i/2)) + "\n")
	}
	view := psView(t, b.String())
	var smallLines []string
	for _, l := range strings.Split(view, "\n") {
		if strings.HasPrefix(l, "# app small ") {
			smallLines = append(smallLines, l)
		}
	}
	if len(smallLines) != 1 || !strings.Contains(smallLines[0], "PIDs 100 101 102 103 104") {
		t.Fatalf("command 'small' mislabelled or merged: %q\n%s", smallLines, view)
	}
}

func TestListingLsDatedNamesListedAndCapped(t *testing.T) {
	var b strings.Builder
	b.WriteString("total 9\n")
	for i := 0; i < 15; i++ {
		fmt.Fprintf(&b, "-rw-r--r-- 1 dev dev %6d Mar  3 10:%02d backup_2024%04d.tar\n", 100+i, i, 101+i*37)
	}
	for i := 0; i < 5; i++ {
		fmt.Fprintf(&b, "-rw-r--r-- 1 dev dev %6d Mar  3 10:%02d blob-%08x.bin\n", 100+i, i, 0xdeadbee0+i*977)
	}
	view := psView(t, b.String())
	if !strings.Contains(view, "20240101") || !strings.Contains(view, "backup_{") {
		t.Errorf("dated names not listed:\n%s", view)
	}
	if !strings.Contains(view, "<hex>") || strings.Contains(view, "deadbee") {
		t.Errorf("hash names must stay counted:\n%s", view)
	}
	// Cap: many irregular dates list at most listingMaxParts values.
	var c strings.Builder
	c.WriteString("total 9\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&c, "-rw-r--r-- 1 dev dev %6d Mar  3 10:00 snap_%08d.tar\n", 100, 20240101+i*i*3+i)
	}
	v := psView(t, c.String())
	if !strings.Contains(v, "more}") || strings.Count(v, ",") > listingMaxParts+5 {
		t.Errorf("date list not capped:\n%s", v)
	}
}

func TestListingLsPrivateDirsVisible(t *testing.T) {
	var b strings.Builder
	b.WriteString("total 9\n")
	for i := 0; i < 14; i++ {
		fmt.Fprintf(&b, "-rw-r--r-- 1 dev dev %6d Mar  3 10:%02d file_%02d.txt\n", 100+i, i, i)
	}
	b.WriteString("drwxr-xr-x 2 dev dev 4096 Mar  3 10:00 public\n")
	b.WriteString("drwx------ 2 dev dev 4096 Mar  3 10:00 secrets\n")
	b.WriteString("drwx------ 2 dev dev 4096 Mar  3 10:00 .ssh\n")
	view := psView(t, b.String())
	if !strings.Contains(view, "# private-dir (2): ") || !strings.Contains(view, "secrets") || !strings.Contains(view, ".ssh") {
		t.Errorf("private dirs not shown as their own visible class:\n%s", view)
	}
	if !strings.Contains(view, "# dir (1): public") {
		t.Errorf("ordinary dir class wrong:\n%s", view)
	}
}
