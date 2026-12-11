package compact

import "testing"

func TestLiteralInvariantsIgnoreCodecExceptions(t *testing.T) {
	for _, tc := range []struct{ original, view string }{
		{"--- PASS: TestOne (0.017s)\n", "[passed: 1] omitted 1 line"},
		{"src/project/file.go\n", "# root: src/project/\n## file.go"},
	} {
		if !VerifyProtectedInvariants(tc.original, tc.view).Passed {
			t.Fatalf("fixture does not exercise codec exception: %q", tc.view)
		}
		if VerifyLiteralInvariants(tc.original, tc.view).Passed {
			t.Fatalf("strict check accepted codec exception: %q", tc.view)
		}
	}
}
