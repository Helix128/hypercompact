package fs

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"hypercompact/internal/domain/compact"
)

func TestExpandedTestAndBuildParsers(t *testing.T) {
	// 1. Go tests
	var goOut strings.Builder
	for i := range 200 {
		fmt.Fprintf(&goOut, "=== RUN   TestCase_%03d\n--- PASS: TestCase_%03d (0.00s)\n", i, i)
	}
	goOut.WriteString("PASS\nok  \thypercompact/internal/session\t0.123s\n")
	foldedGo := compact.Compact("", goOut.String(), "ref1", "hc-hooks show")
	if len(foldedGo) >= len(goOut.String()) || !strings.Contains(foldedGo, "all 200 Go tests below passed") || !strings.Contains(foldedGo, "TestCase_199\n") {
		t.Fatalf("unexpected Go test fold: len=%d->%d", len(goOut.String()), len(foldedGo))
	}

	// 2. Pytest
	var pyOut strings.Builder
	for i := range 200 {
		fmt.Fprintf(&pyOut, "tests/test_app.py::test_case_%03d PASSED [ %2d%%]\n", i, (i%99)+1)
	}
	pyOut.WriteString("======================= 200 passed in 0.45s =======================\n")
	foldedPy := compact.Compact("", pyOut.String(), "ref2", "hc-hooks show")
	if len(foldedPy) >= len(pyOut.String()) || !strings.Contains(foldedPy, "all 200 pytest cases below passed") {
		t.Fatalf("unexpected pytest fold: len=%d->%d", len(pyOut.String()), len(foldedPy))
	}

	// 3. JS/TS tests (Vitest/Jest)
	var jsOut strings.Builder
	for i := range 200 {
		fmt.Fprintf(&jsOut, " ✓ src/app.test.ts > suite > case_%03d (2 ms)\n", i)
	}
	foldedJS := compact.Compact("", jsOut.String(), "ref3", "hc-hooks show")
	if len(foldedJS) >= len(jsOut.String()) || !strings.Contains(foldedJS, "all 200 JS/TS tests below passed") {
		t.Fatalf("unexpected JS test fold: len=%d->%d", len(jsOut.String()), len(foldedJS))
	}

	// 4. Benign build progress, preserving warnings
	var buildOut strings.Builder
	for i := range 100 {
		fmt.Fprintf(&buildOut, "   Compiling crate_%03d v0.1.0\n", i)
	}
	buildOut.WriteString("warning: unused variable\n")
	for i := range 20 {
		fmt.Fprintf(&buildOut, "   Compiling tail_%03d v0.1.0\n", i)
	}
	foldedBuild := compact.Compact("", buildOut.String(), "ref4", "hc-hooks show")
	if !strings.Contains(foldedBuild, "warning: unused variable\n") || !strings.Contains(foldedBuild, "omitted 96 build/progress lines") {
		t.Fatalf("unexpected build progress fold: %s", foldedBuild)
	}
}

func TestStructuredSearchWebAndRecentRefs(t *testing.T) {
	s, _, err := CreateWithRecover(filepath.Join(t.TempDir(), "st"), t.TempDir(), "claude|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Structured uniform JSON records
	var sb strings.Builder
	sb.WriteString("{\n  \"total\": 80,\n  \"items\": [\n")
	for i := range 80 {
		comma := ","
		if i == 79 {
			comma = ""
		}
		fmt.Fprintf(&sb, "    {\n      \"id\": %d,\n      \"name\": \"item_%03d\",\n      \"status\": \"active\"\n    }%s\n", i, i, comma)
	}
	sb.WriteString("  ]\n}\n")
	origJSON := sb.String()
	viewJSON, err := s.ProjectStructured("mcp_1", origJSON)
	if err != nil {
		t.Fatal(err)
	}
	if len(viewJSON) >= len(origJSON) || !strings.Contains(viewJSON, "80 uniform records") {
		t.Fatalf("expected uniform table compaction, got len=%d->%d", len(origJSON), len(viewJSON))
	}

	// Grep grouped search
	var grepOut strings.Builder
	for i := range 150 {
		fmt.Fprintf(&grepOut, "internal/very/long/package/path/file_%d.go:%d:func helper_%d() {}\n", i/15, i+1, i)
	}
	viewGrep, err := s.ProjectSearch("grep_1", grepOut.String())
	if err != nil {
		t.Fatal(err)
	}
	if len(viewGrep) >= len(grepOut.String()) || !strings.Contains(viewGrep, "grouped 150 grep hits") || !strings.Contains(viewGrep, "# root: internal/very/long/package/path/") {
		t.Fatalf("expected grep grouping compaction with root prefix, got len=%d->%d", len(grepOut.String()), len(viewGrep))
	}

	// Find / Glob path list grouping with common dir prefix
	var findOut strings.Builder
	for i := range 120 {
		fmt.Fprintf(&findOut, "internal/very/long/package/path/sub_%d/file_%03d.go\n", i%6, i)
	}
	viewFind, err := s.ProjectSearch("find_1", findOut.String())
	if err != nil {
		t.Fatal(err)
	}
	if len(viewFind) >= len(findOut.String()) || !strings.Contains(viewFind, "# root: internal/very/long/package/path/") {
		t.Fatalf("expected find path grouping, got len=%d->%d", len(findOut.String()), len(viewFind))
	}

	// Web boilerplate
	webOut := strings.Repeat("Navigation Menu\n\n\n\n\n\n\n\n", 250) + strings.Repeat("Footer Link\n", 100) + "Actual article body\n"
	viewWeb, err := s.ProjectKind("web_1", "web", webOut)
	if err != nil {
		t.Fatal(err)
	}
	if len(viewWeb) >= len(webOut) || !strings.Contains(viewWeb, "Actual article body\n") {
		t.Fatalf("expected web compaction, got len=%d->%d", len(webOut), len(viewWeb))
	}

	refs, err := s.RecentRefs(8)
	if err != nil || len(refs) != 4 {
		t.Fatalf("expected 4 recent refs, got %v (err=%v)", refs, err)
	}
	for _, r := range refs {
		if _, err := s.Show(r); err != nil {
			t.Fatalf("Show(%s) failed: %v", r, err)
		}
	}
}

func TestFoldAutoGenericAndJSON(t *testing.T) {
	s, _, err := CreateWithRecover(filepath.Join(t.TempDir(), "st"), t.TempDir(), "codex|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// 1. Generic repetitive log with varying numbers/hex
	var logBuf strings.Builder
	for i := range 180 {
		fmt.Fprintf(&logBuf, "[12:00:%02d] worker=%d addr=0x%08x processed item %03d ok\n", i%60, i%4, i*4096, i)
	}
	logBuf.WriteString("warning: generic_log_sentinel\n")
	origLog := logBuf.String()
	viewLog, err := s.ProjectAuto("auto_log", origLog)
	if err != nil {
		t.Fatal(err)
	}
	if len(viewLog)*5 > len(origLog)*4 || !strings.Contains(viewLog, "warning: generic_log_sentinel\n") || !strings.Contains(viewLog, "omitted ") {
		t.Fatalf("expected generic template fold, got len=%d->%d\n%s", len(origLog), len(viewLog), viewLog)
	}

	// 2. Massive unstructured output (>12 KB) preserving head, middle warning, and tail
	var hugeBuf strings.Builder
	for i := range 220 {
		if i == 110 {
			hugeBuf.WriteString("warning: middle_unstructured_sentinel\n")
			continue
		}
		fmt.Fprintf(&hugeBuf, "line_%03d alpha_%d beta_%s gamma_%d delta_%s epsilon_payload_data\n",
			i, i*3, strings.Repeat("x", (i%13)+5), i*7, strings.Repeat("y", (i%11)+5))
	}
	origHuge := hugeBuf.String()
	viewHuge, err := s.ProjectAuto("auto_huge", origHuge)
	if err != nil {
		t.Fatal(err)
	}
	if len(viewHuge)*5 > len(origHuge)*4 || !strings.Contains(viewHuge, "warning: middle_unstructured_sentinel\n") {
		t.Fatalf("expected huge unstructured fold preserving middle warning, got len=%d->%d", len(origHuge), len(viewHuge))
	}

	// 3. JSON CLI output via ProjectAuto
	var jsonBuf strings.Builder
	jsonBuf.WriteString("[\n")
	for i := range 80 {
		comma := ","
		if i == 79 {
			comma = ""
		}
		fmt.Fprintf(&jsonBuf, "  {\"id\": %d, \"state\": \"open\", \"title\": \"Issue number %03d\"}%s\n", i, i, comma)
	}
	jsonBuf.WriteString("]\n")
	origJSON := jsonBuf.String()
	viewJSON, err := s.ProjectAuto("auto_json", origJSON)
	if err != nil {
		t.Fatal(err)
	}
	if len(viewJSON)*5 > len(origJSON)*4 || !strings.Contains(viewJSON, "80 JSON records") ||
		s.data.Decisions["auto_json"].Kind != compact.JSONColumnsV1 {
		t.Fatalf("expected JSON auto-detection fold, got len=%d->%d", len(origJSON), len(viewJSON))
	}
	agy, _, err := Create(filepath.Join(t.TempDir(), "store"), t.TempDir(), "agy|compact")
	if err != nil {
		t.Fatal(err)
	}
	defer agy.Close()
	policy := compact.DefaultCostPolicy()
	policy.Approved = map[string]bool{compact.JSONColumnsV1: true, compact.ExistingFold: true}
	agyView, err := agy.ProjectRoutedWithPolicy("routed_json", "auto", origJSON, policy)
	if err != nil || strings.Contains(agyView, "JSON records; columns") {
		t.Fatalf("fixture session selected a native hook codec: %v", err)
	}

	// Exact recovery for all 3
	refs, err := s.RecentRefs(8)
	if err != nil || len(refs) != 3 {
		t.Fatalf("expected 3 refs, got %v (err=%v)", refs, err)
	}
	originals := map[string]bool{origLog: false, origHuge: false, origJSON: false}
	for _, r := range refs {
		got, err := s.Show(r)
		if err != nil {
			t.Fatalf("Show(%s) error: %v", r, err)
		}
		if _, ok := originals[got]; !ok {
			t.Fatalf("Show(%s) returned unexpected content", r)
		}
		originals[got] = true
	}
	for _, seen := range originals {
		if !seen {
			t.Fatal("missing recovered original")
		}
	}
}
