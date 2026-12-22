package compact

import (
	"fmt"
	"strings"
	"testing"
)

// A failed test's message printed among near-identical passing lines must stay
// in the view word for word.

func goVerbose(n int, name func(int) string, msg map[int]string, parallel bool) string {
	var b strings.Builder
	b.WriteString("=== RUN   TestNet\n")
	if parallel {
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "=== RUN   TestNet/%s\n=== PAUSE TestNet/%s\n", name(i), name(i))
		}
	}
	verb := "RUN  "
	if parallel {
		verb = "CONT "
	}
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "=== %s TestNet/%s\n    price_test.go:17: checking quantity %d\n", verb, name(i), i)
		if m := msg[i]; m != "" {
			b.WriteString(m)
		}
	}
	b.WriteString("--- FAIL: TestNet (0.08s)\n")
	for i := 1; i <= n; i++ {
		status := "PASS"
		if msg[i] != "" {
			status = "FAIL"
		}
		fmt.Fprintf(&b, "    --- %s: TestNet/%s (0.00s)\n", status, name(i))
	}
	b.WriteString("FAIL\nFAIL\texample.com/app/price\t0.080s\nFAIL\n")
	return b.String()
}

func assertKept(t *testing.T, original string, want ...string) {
	t.Helper()
	for _, kind := range []string{"auto", "failing-test"} {
		out := Compact(kind, original, "idm", "")
		if len(out)*2 > len(original) {
			t.Errorf("%s: weak fold %d -> %d", kind, len(original), len(out))
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: lost %q", kind, w)
			}
		}
	}
}

func qty(i int) string { return fmt.Sprintf("qty=%04d", i) }

// wordName gives every subtest a name of its own shape.
func wordName(i int) string {
	return string([]byte{'a' + byte(i/676), 'a' + byte(i/26%26), 'a' + byte(i%26)})
}

func TestGoSubtestFailureMessageKept(t *testing.T) {
	const n = 1000
	msg := "    price_test.go:19: Net(1000, 100) = 1000, want 900\n"
	for _, at := range []int{30, n / 2, n - 30} {
		for _, parallel := range []bool{false, true} {
			for label, name := range map[string]func(int) string{"qty": qty, "words": wordName} {
				t.Run(fmt.Sprintf("%d/%v/%s", at, parallel, label), func(t *testing.T) {
					assertKept(t, goVerbose(n, name, map[int]string{at: msg}, parallel), msg)
				})
			}
		}
	}
}

func TestGoSeveralFailureMessagesKept(t *testing.T) {
	msgs := map[int]string{}
	var want []string
	// Enough same-shaped messages that they are not rare, plus a multi-line one.
	for i := 100; i < 1900; i += 20 {
		msgs[i] = fmt.Sprintf("    price_test.go:19: Net(%d) = 1, want 2\n", i)
		want = append(want, msgs[i])
	}
	msgs[1001] = "    price_test.go:30: mismatch\n        -old\n        +new\n"
	want = append(want, msgs[1001])
	assertKept(t, goVerbose(2000, qty, msgs, false), want...)
}

func TestInlineRunnerFailureMessagesKept(t *testing.T) {
	const n, at = 1000, 500
	const msg = "Net(1000, 100) = 1000, want 900\n"
	// A shared teardown line keeps the message away from the status line.
	runners := map[string]struct{ head, pass, fail, tail string }{
		"pytest -v -s":      {"", "t.py::test_net[%d] checking\nteardown %d\nPASSED\n", "t.py::test_net[%d] checking\n" + msg + "teardown %d\nFAILED\n", "== 1 failed, 999 passed in 1.00s ==\n"},
		"cargo --nocapture": {"running 1000 tests\n", "checking %d\nteardown %d\ntest net::case ... ok\n", "checking %d\n" + msg + "teardown %d\ntest net::case ... FAILED\n", "test result: FAILED. 999 passed; 1 failed\n"},
		"jest":              {"", "  console.log\n    checking %d of %d\n\n", "  console.log\n    checking %d of %d\n" + msg + "\n", "Tests: 1 failed, 999 passed\n"},
		"ctest -V":          {"", "%d: checking\n%d: teardown\nTest: net ...   Passed\n", "%d: checking\n" + msg + "%d: teardown\nTest: net ...***Failed\n", "99% tests passed, 1 tests failed out of 1000\n"},
	}
	for label, r := range runners {
		for _, pos := range []int{30, at, n - 30} {
			t.Run(fmt.Sprintf("%s/%d", label, pos), func(t *testing.T) {
				var b strings.Builder
				b.WriteString(r.head)
				for i := 1; i <= n; i++ {
					f := r.pass
					if i == pos {
						f = r.fail
					}
					fmt.Fprintf(&b, f, i, i)
				}
				b.WriteString(r.tail)
				assertKept(t, b.String(), msg)
			})
		}
	}
}
