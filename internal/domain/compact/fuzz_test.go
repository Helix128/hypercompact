package compact

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

const fuzzID = "1a2b3c4d5e6f"

var fuzzKinds = []string{"", "auto", "mcp", "structured", "search", "web", "failing-test", "ast", "persistent", "bash"}

var recoverPtr = regexp.MustCompile(`recover: hypercomp show ([0-9a-f]+)`)

func repeatLines(f string, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, f, i, i)
	}
	return b.String()
}

func fuzzSeeds() []string {
	return []string{
		"",
		"\n",
		"no trailing newline",
		"=== RUN   TestA\n--- PASS: TestA (0.00s)\n=== RUN   TestB\n--- FAIL: TestB (0.01s)\n    b_test.go:12: got 1, want 2\nFAIL\nFAIL\texample.com/pkg\t0.012s\n",
		repeatLines("--- PASS: TestCase%d (0.%02ds)\n", 80) + "PASS\nok  \texample.com/pkg\t0.5s\n",
		"============ test session starts ============\ncollected 3 items\n\ntest_a.py ..F [100%]\n\n=== FAILURES ===\n___ test_c ___\n    assert 1 == 2\nE   assert 1 == 2\ntest_a.py:9: AssertionError\n=== 1 failed, 2 passed in 0.03s ===\n",
		"src/app.ts(12,5): error TS2322: Type 'string' is not assignable to type 'number'.\nsrc/app.ts(40,1): error TS2304: Cannot find name 'foo'.\n",
		"main.c:10:5: error: expected ';' before 'return'\nmain.c:3:1: warning: unused variable 'x' [-Wunused-variable]\nmake: *** [all] Error 1\n",
		repeatLines("2024-01-02T03:04:05Z INFO request %d served in %dms\n", 200) + "2024-01-02T03:04:06Z ERROR panic: boom\n",
		"total 12\ndrwxr-xr-x  2 u u 4096 Jan  1 00:00 .\ndrwxr-xr-x 20 u u 4096 Jan  1 00:00 ..\n-rw-r--r--  1 u u  120 Jan  1 00:00 a.go\n",
		`{"items":[` + strings.TrimSuffix(repeatLines(`{"id":%d,"name":"n%d","ok":true},`, 60), ",") + `]}`,
		`[{"a":1,"b":"x"},{"a":2,"b":"y"}]`,
		repeatLines("internal/domain/compact/file%d.go:%d: match here\n", 60),
		strings.Repeat(cargoProgress, 100),
		"npm warn deprecated inflight: no longer supported\nadded 300 packages\n",
		"\xff\xfe invalid utf8 \x00\n",
	}
}

// checkRecoverable asserts the view is the original or carries a pointer to a
// store entry that returns the original byte-exact.
func checkRecoverable(t *testing.T, what, kind, original, view string) {
	t.Helper()
	if view == original {
		return
	}
	store := map[string]string{fuzzID: original}
	m := recoverPtr.FindStringSubmatch(view)
	if m == nil {
		t.Fatalf("%s kind=%q: folded view has no recover pointer\noriginal=%q\nview=%q", what, kind, original, view)
	}
	if got := store[m[1]]; got != original {
		t.Fatalf("%s kind=%q: pointer %q does not resolve to original", what, kind, m[1])
	}
	// Line-range recovery must agree with the stored original.
	if n := strings.Count(original, "\n"); n > 0 {
		if got, err := SliceLines(original, fmt.Sprintf("1:%d", n)); err != nil || !strings.HasPrefix(original, got) {
			t.Fatalf("%s: SliceLines(1:%d) = %q, %v", what, n, got, err)
		}
	}
}

func checkAll(t *testing.T, original string) {
	t.Helper()
	policy := DefaultCostPolicy()
	for _, kind := range fuzzKinds {
		v1 := Compact(kind, original, fuzzID, "")
		if v2 := Compact(kind, original, fuzzID, ""); v1 != v2 {
			t.Fatalf("Compact kind=%q nondeterministic for %q", kind, original)
		}
		checkRecoverable(t, "Compact", kind, original, v1)

		k1, r1 := SelectReplay(kind, original, fuzzID, "", 0, policy.Evaluate)
		k2, r2 := SelectReplay(kind, original, fuzzID, "", 0, policy.Evaluate)
		if k1 != k2 || r1 != r2 {
			t.Fatalf("SelectReplay kind=%q nondeterministic for %q", kind, original)
		}
		checkRecoverable(t, "SelectReplay", kind, original, r1)
		if r1 != original && !VerifyProtectedInvariants(original, r1).Passed {
			t.Fatalf("SelectReplay kind=%q selected view violating invariants\noriginal=%q\nview=%q", kind, original, r1)
		}
	}
	for _, c := range Candidates("auto", original, fuzzID, "") {
		if c.Kind != "literal" && c.Verified {
			checkRecoverable(t, "Candidate "+c.Kind, "auto", original, c.Text)
		}
	}
	p1 := FoldPersistent(original, fuzzID, "")
	if p2 := FoldPersistent(original, fuzzID, ""); p1 != p2 {
		t.Fatalf("FoldPersistent nondeterministic for %q", original)
	}
	checkRecoverable(t, "FoldPersistent", "persistent", original, p1)
}

func FuzzFoldRecoverable(f *testing.F) {
	for _, s := range fuzzSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, original string) { checkAll(t, original) })
}

// TestFoldSeedProperties runs the same properties over the seeds plus
// truncations and repetitions, so plain `go test` exercises them.
func TestFoldSeedProperties(t *testing.T) {
	for i, s := range fuzzSeeds() {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			checkAll(t, s)
			checkAll(t, s+s)
			for _, cut := range []int{len(s) / 3, len(s) / 2, len(s) - 1} {
				if cut > 0 && cut < len(s) {
					checkAll(t, s[:cut])
				}
			}
		})
	}
}
