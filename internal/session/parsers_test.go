package session

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestExpandedTestAndBuildParsers(t *testing.T) {
	// 1. Go tests
	var goOut strings.Builder
	for i := range 200 {
		fmt.Fprintf(&goOut, "=== RUN   TestCase_%03d\n--- PASS: TestCase_%03d (0.00s)\n", i, i)
	}
	goOut.WriteString("PASS\nok  \thypercompact/internal/session\t0.123s\n")
	foldedGo := foldWithRecover(goOut.String(), "ref1", "hc-hooks show")
	if len(foldedGo) >= len(goOut.String()) || !strings.Contains(foldedGo, "all 200 Go tests below passed") || !strings.Contains(foldedGo, "TestCase_199\n") {
		t.Fatalf("unexpected Go test fold: len=%d->%d", len(goOut.String()), len(foldedGo))
	}

	// 2. Pytest
	var pyOut strings.Builder
	for i := range 200 {
		fmt.Fprintf(&pyOut, "tests/test_app.py::test_case_%03d PASSED [ %2d%%]\n", i, (i%99)+1)
	}
	pyOut.WriteString("======================= 200 passed in 0.45s =======================\n")
	foldedPy := foldWithRecover(pyOut.String(), "ref2", "hc-hooks show")
	if len(foldedPy) >= len(pyOut.String()) || !strings.Contains(foldedPy, "all 200 pytest cases below passed") {
		t.Fatalf("unexpected pytest fold: len=%d->%d", len(pyOut.String()), len(foldedPy))
	}

	// 3. JS/TS tests (Vitest/Jest)
	var jsOut strings.Builder
	for i := range 200 {
		fmt.Fprintf(&jsOut, " ✓ src/app.test.ts > suite > case_%03d (2 ms)\n", i)
	}
	foldedJS := foldWithRecover(jsOut.String(), "ref3", "hc-hooks show")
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
	foldedBuild := foldWithRecover(buildOut.String(), "ref4", "hc-hooks show")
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
	if len(viewGrep) >= len(grepOut.String()) || !strings.Contains(viewGrep, "grouped 150 grep hits") {
		t.Fatalf("expected grep grouping compaction, got len=%d->%d", len(grepOut.String()), len(viewGrep))
	}

	// Web boilerplate
	webOut := strings.Repeat("Navigation Menu\n\n\n\n\n\n\n\n", 250) + strings.Repeat("Footer Link\n", 100) + "Actual article body\n"
	viewWeb, err := s.ProjectWeb("web_1", webOut)
	if err != nil {
		t.Fatal(err)
	}
	if len(viewWeb) >= len(webOut) || !strings.Contains(viewWeb, "Actual article body\n") {
		t.Fatalf("expected web compaction, got len=%d->%d", len(webOut), len(viewWeb))
	}

	refs, err := s.RecentRefs(8)
	if err != nil || len(refs) != 3 {
		t.Fatalf("expected 3 recent refs, got %v (err=%v)", refs, err)
	}
	for _, r := range refs {
		if _, err := s.Show(r); err != nil {
			t.Fatalf("Show(%s) failed: %v", r, err)
		}
	}
}
