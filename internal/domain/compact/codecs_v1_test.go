package compact

import (
	"fmt"
	"strings"
	"testing"
)

func TestTableSchemaCodec(t *testing.T) {
	// 1. Uniform JSON object-array
	var jsonArr strings.Builder
	jsonArr.WriteString("[\n")
	for i := 0; i < 6; i++ {
		if i > 0 {
			jsonArr.WriteString(",\n")
		}
		fmt.Fprintf(&jsonArr, `  {"id": %d, "name": "svc-%d", "status": "healthy", "latency_ms": %d}`, i+1, i+1, 10+i)
	}
	jsonArr.WriteString("\n]")
	cands := Candidates("structured", jsonArr.String(), "tbl1", "")
	var found bool
	for _, c := range cands {
		if c.Kind == TableSchemaV1 {
			found = true
			if !c.Verified || !c.Recoverable {
				t.Fatalf("table-schema not verified/recoverable: %+v", c)
			}
			if !strings.Contains(c.Text, "id\tlatency_ms\tname\tstatus") || !strings.Contains(c.Text, "svc-6") {
				t.Fatalf("unexpected table-schema text:\n%s", c.Text)
			}
			replayed, ok := Replay(TableSchemaV1, jsonArr.String(), "tbl1", "")
			if !ok || replayed != c.Text {
				t.Fatalf("replay mismatch: ok=%v\ngot:\n%s\nwant:\n%s", ok, replayed, c.Text)
			}
		}
	}
	if !found {
		t.Fatalf("missing %s candidate for JSON array", TableSchemaV1)
	}

	// 1b. Near-homogeneous JSON object-array (optional field omitted on some rows)
	nearHomog := `[
  {"id": 101, "service": "gateway", "status": "ok"},
  {"id": 102, "service": "worker", "status": "degraded", "owner": "sre-team"},
  {"id": 103, "service": "billing", "status": "ok"},
  {"id": 104, "service": "search", "status": "ok", "owner": "core-team"}
]`
	replayedNear, ok := Replay(TableSchemaV1, nearHomog, "tbl1b", "")
	if !ok || !strings.Contains(replayedNear, "id\towner\tservice\tstatus") || !strings.Contains(replayedNear, "sre-team") {
		t.Fatalf("near-homogeneous JSON table replay failed: ok=%v\n%s", ok, replayedNear)
	}
	if rep := VerifyProtectedInvariants(nearHomog, replayedNear); !rep.Passed {
		t.Fatalf("near-homogeneous JSON table failed invariants: %+v", rep.Violations)
	}

	// 2. Markdown pipe table
	md := strings.Join([]string{
		"| Service        | Port  | Status   |",
		"| -------------- | ----- | -------- |",
		"| api-gateway    | 8080  | ready    |",
		"| auth-worker    | 8081  | ready    |",
		"| billing-engine | 8082  | degraded |",
		"| search-index   | 8083  | ready    |",
	}, "\n") + "\n"
	replayedMD, ok := Replay(TableSchemaV1, md, "tbl2", "")
	if !ok || !strings.Contains(replayedMD, "Service | Port | Status") || !strings.Contains(replayedMD, "billing-engine | 8082 | degraded") {
		t.Fatalf("markdown table replay failed: ok=%v\n%s", ok, replayedMD)
	}
	if rep := VerifyProtectedInvariants(md, replayedMD); !rep.Passed {
		t.Fatalf("markdown table failed invariants: %+v", rep.Violations)
	}

	// 3. Aligned whitespace table
	aligned := strings.Join([]string{
		"NAME                  READY   STATUS    RESTARTS   AGE",
		"pod-alpha-001         1/1     Running   0          12d",
		"pod-beta-002          1/1     Running   1          12d",
		"pod-gamma-003         0/1     CrashLoop  4          12d",
		"pod-delta-004         1/1     Running   0          12d",
		"pod-epsilon-005       1/1     Running   0          12d",
		"pod-zeta-006          1/1     Running   2          12d",
	}, "\n") + "\n"
	replayedAligned, ok := Replay(TableSchemaV1, aligned, "tbl3", "")
	if !ok || !strings.Contains(replayedAligned, "pod-gamma-003\t0/1\tCrashLoop\t4\t12d") {
		t.Fatalf("aligned table replay failed: ok=%v\n%s", ok, replayedAligned)
	}
	if rep := VerifyProtectedInvariants(aligned, replayedAligned); !rep.Passed {
		t.Fatalf("aligned table failed invariants: %+v", rep.Violations)
	}
}

func TestSearchGroupedCodec(t *testing.T) {
	var orig strings.Builder
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&orig, "internal/domain/compact/router.go:%d:func helper_%d() error {\n", i*10, i)
	}
	for i := 1; i <= 3; i++ {
		fmt.Fprintf(&orig, "internal/domain/compact/replay.go:%d:return nil // step %d\n", i*20, i)
	}
	replayed, ok := Replay(SearchGroupedV1, orig.String(), "srch1", "")
	if !ok {
		t.Fatalf("Replay(%s) unsupported", SearchGroupedV1)
	}
	if !strings.Contains(replayed, "# root: internal/domain/compact/") ||
		!strings.Contains(replayed, "## router.go") ||
		!strings.Contains(replayed, "50:func helper_5() error {") {
		t.Fatalf("unexpected search-grouped output:\n%s", replayed)
	}
	if rep := VerifyProtectedInvariants(orig.String(), replayed); !rep.Passed {
		t.Fatalf("search-grouped failed invariants: %+v", rep.Violations)
	}
}

func TestMixedTestsCodec(t *testing.T) {
	var orig strings.Builder
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&orig, "=== RUN   TestFast_%02d\n--- PASS: TestFast_%02d (0.00s)\n", i, i)
	}
	orig.WriteString("=== RUN   TestSkippedCase\n--- SKIP: TestSkippedCase (0.00s)\n    skip_test.go:11: skipped on linux\n")
	orig.WriteString("=== RUN   TestAuthFailure\n    auth_test.go:42: expected 200 got 401\n--- FAIL: TestAuthFailure (0.15s)\n")
	orig.WriteString("FAIL\tpkg/auth\t0.321s\n")

	replayed, ok := Replay(MixedTestsV1, orig.String(), "tst1", "")
	if !ok {
		t.Fatalf("Replay(%s) unsupported", MixedTestsV1)
	}
	for _, mustKeep := range []string{
		"[passed: 10 Go tests omitted, original lines 3:22; recover: hypercomp show tst1 --lines 3:22]",
		"--- SKIP: TestSkippedCase (0.00s)",
		"auth_test.go:42: expected 200 got 401",
		"--- FAIL: TestAuthFailure (0.15s)",
		"FAIL\tpkg/auth\t0.321s",
	} {
		if !strings.Contains(replayed, mustKeep) {
			t.Fatalf("mixed-tests dropped %q:\n%s", mustKeep, replayed)
		}
	}
	if rep := VerifyProtectedInvariants(orig.String(), replayed); !rep.Passed {
		t.Fatalf("mixed-tests failed invariants: %+v", rep.Violations)
	}
}

func TestPathPrefixCodec(t *testing.T) {
	paths := []string{
		"internal/domain/compact/router.go",
		"internal/domain/compact/replay.go",
		"internal/domain/compact/invariants.go",
		"internal/domain/compact/cost_policy.go",
		"internal/domain/compact/diagnostics.go",
		"internal/domain/compact/tables.go",
	}
	orig := strings.Join(paths, "\n") + "\n"
	replayed, ok := Replay(PathPrefixV1, orig, "pp1", "")
	if !ok {
		t.Fatalf("Replay(%s) unsupported", PathPrefixV1)
	}
	if !strings.Contains(replayed, "# root: internal/domain/compact/") || !strings.Contains(replayed, "invariants.go") {
		t.Fatalf("unexpected path-prefix output:\n%s", replayed)
	}
	if rep := VerifyProtectedInvariants(orig, replayed); !rep.Passed {
		t.Fatalf("path-prefix failed invariants: %+v", rep.Violations)
	}
}

func TestMultiFileAndWideGapDiagnostics(t *testing.T) {
	orig := strings.Join([]string{
		"internal/domain/compact/alpha.go:10:4: error[E0308]: expected u64, found u32",
		"internal/domain/compact/alpha.go:12:4: note: first seen here",
		"internal/domain/compact/alpha.go:14:4: note: second seen here",
		"internal/domain/compact/alpha.go:16:4: note: third seen here",
		"internal/domain/compact/alpha.go:100000:9: warning: must not exceed 17 ms",
		"internal/domain/compact/beta.go:25:3: note: type alias used here",
		"internal/domain/compact/beta.go:27:7: fatal error: missing dependency v2.1.0",
		"internal/domain/compact/beta.go:29:1: note: check Cargo.toml",
		"internal/domain/compact/beta.go:31:1: note: check Cargo.lock",
		"internal/domain/compact/beta.go:33:1: note: check build.rs",
	}, "\n") + "\n"

	col, okCol := Replay(DiagnosticsColumnarV1, orig, "d1", "")
	if !okCol {
		t.Fatalf("Replay diagnostics failed: col=%v", okCol)
	}
	if !strings.Contains(col, "File: internal/domain/compact/alpha.go") || !strings.Contains(col, "File: internal/domain/compact/beta.go") {
		t.Fatalf("multi-file header missing in columnar:\n%s", col)
	}
	if !strings.Contains(col, "100000:9: warning:") || !strings.Contains(col, "27:7: fatal error:") {
		t.Fatalf("wide-gap/multi-file columnar behavior unexpected:\n%s", col)
	}
	if rep := VerifyProtectedInvariants(orig, col); !rep.Passed {
		t.Fatalf("diagnostics-columnar failed invariants: %+v", rep.Violations)
	}

	// SelectReplayWithApproved should route to the approved pinned kind.
	kind, view := SelectReplayWithApproved("auto", orig, "d1", "", 1,
		map[string]bool{DiagnosticsColumnarV1: true},
		func(c Candidate) (Costs, bool) {
			return Costs{Text: EstimateTokens(c.Text)}, true
		})
	if kind != DiagnosticsColumnarV1 || view != col {
		t.Fatalf("SelectReplayWithApproved selected kind=%q", kind)
	}
}
