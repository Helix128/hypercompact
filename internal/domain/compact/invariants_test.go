package compact

import (
	"strings"
	"testing"
)

func TestVerifyProtectedInvariantsPositiveAndAdversarialTamper(t *testing.T) {
	orig := strings.Join([]string{
		"exit status 1",
		"src/main.rs:10001:4: error[E0308]: expected u64 got u32 in pkg.Run",
		"warning: v2.1.0-rc.1 must not exceed 17 ms (limit <= 20, != 0, never retry only once)",
		"INC-9042 commit deadbeef1234",
		"FAIL TestAuth expected 200 got 401",
		"assert 401 == 200",
		"example.(*worker).run(0x1)",
		"\t/src/worker.go:381 +0x17",
		"--- a/src/main.rs",
		"+++ b/src/main.rs",
		"@@ -10,4 +10,5 @@",
	}, "\n") + "\n"

	if rep := VerifyProtectedInvariants(orig, orig); !rep.Passed || len(rep.Violations) != 0 {
		t.Fatalf("identical text failed invariants: %+v", rep)
	}

	tamperCases := []struct {
		name string
		old  string
		new  string
	}{
		{"exit-status", "exit status 1", "exit status 0"},
		{"error-line", "error[E0308]: expected u64 got u32 in pkg.Run", "info: ok"},
		{"warning-line", "warning: v2.1.0-rc.1 must not exceed 17 ms (limit <= 20, != 0, never retry only once)", "note: ok"},
		{"file-path", "src/main.rs", "src/other.rs"},
		{"line-col", "10001:4", "10001:5"},
		{"symbol", "pkg.Run", "pkg.Walk"},
		{"id-incident", "INC-9042", "INC-0000"},
		{"id-hash", "deadbeef1234", "000000000000"},
		{"semver", "v2.1.0-rc.1", "v2.1.0"},
		{"number-unit", "17 ms", "18 ms"},
		{"negation-must-not", "must not", "must"},
		{"constraint-op", "<=", "<"},
		{"constraint-ne", "!=", "=="},
		{"assertion", "expected 200 got 401", "expected 200 got 200"},
		{"stack-offset", "+0x17", "+0x18"},
		{"edit-anchor", "@@ -10,4 +10,5 @@", "@@ -1,1 +1,1 @@"},
	}

	for _, tc := range tamperCases {
		tampered := strings.ReplaceAll(orig, tc.old, tc.new)
		rep := VerifyProtectedInvariants(orig, tampered)
		if rep.Passed || len(rep.Violations) == 0 {
			t.Errorf("tamper %q (%q -> %q) was not caught!", tc.name, tc.old, tc.new)
		}
	}
}

func TestVerifyProtectedInvariantsJSONSchemaContract(t *testing.T) {
	orig := `{"user_id": 42, "role": "admin", "active": true}`
	tampered := `{"uid": 42, "role": "admin", "active": true}`
	if rep := VerifyProtectedInvariants(orig, tampered); rep.Passed {
		t.Fatalf("expected JSON schema key tamper to fail, got passed")
	}
}
