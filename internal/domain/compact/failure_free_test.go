package compact

import (
	"fmt"
	"strings"
)

func numbered(n int, f func(*strings.Builder, int)) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		f(&b, i)
	}
	return b.String()
}

// failureFree are outputs without any failure marker.
func failureFree() map[string]string {
	return map[string]string{
		"go": numbered(900, func(b *strings.Builder, i int) {
			fmt.Fprintf(b, "=== RUN   TestNet/%d\n    price_test.go:17: checking quantity %d\n", i, i)
		}) + "PASS\nok  \texample.com/app/price\t0.080s\n",
		"cargo": "\nrunning 900 tests\n" + numbered(900, func(b *strings.Builder, i int) {
			fmt.Fprintf(b, "test net::case_%d ... checking quantity\nteardown done\nok\n", i)
		}) + "\ntest result: ok. 900 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.08s\n",
		"pytest": numbered(900, func(b *strings.Builder, i int) {
			fmt.Fprintf(b, "test_a.py::test_net[%d] checking %d\nPASSED\n", i, i)
		}) + "============================= 900 passed in 0.50s ==============================\n",
		"node": numbered(900, func(b *strings.Builder, i int) {
			fmt.Fprintf(b, "checking %d\n✔ case %d (0.096269ms)\n", i, i)
		}) + "ℹ tests 900\nℹ pass 900\nℹ fail 0\n",
		"log with scattered unique lines": numbered(3000, func(b *strings.Builder, i int) {
			fmt.Fprintf(b, "checking case %d\nok %d passed\n", i, i)
			if i%25 == 7 {
				fmt.Fprintf(b, "note %s is unusual\n", strings.Repeat("x", i%40+1))
			}
		}),
	}
}
