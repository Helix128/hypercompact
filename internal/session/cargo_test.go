package session

import (
	"fmt"
	"strings"
	"testing"
)

func TestCompactCompleteCargoSuite(t *testing.T) {
	var b strings.Builder
	b.WriteString("running 400 tests\n")
	for i := range 400 {
		fmt.Fprintf(&b, "test parse::case_%d ... ok\n", i)
	}
	b.WriteString("\ntest result: ok. 400 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.12s\n")
	v := fold(b.String(), "abc")
	if !strings.Contains(v, "all 400 tests below passed") || !strings.Contains(v, "parse::case_398\nparse::case_399\n") || !strings.HasSuffix(v, "finished in 0.12s\n") {
		t.Fatal("lost test identities or totals")
	}
	for _, bad := range []string{strings.Replace(b.String(), "400 passed", "399 passed", 1), strings.Replace(b.String(), " ... ok", " ... FAILED", 1), strings.Replace(b.String(), "test parse", "warning: important\ntest parse", 1)} {
		if fold(bad, "abc") != bad {
			t.Fatal("folded incomplete or mixed report")
		}
	}
}
