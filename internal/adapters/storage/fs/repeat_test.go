package fs

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"hypercompact/internal/domain/compact"
)

func TestIdenticalPassingResults(t *testing.T) {
	var pytest, vitest strings.Builder
	for i := 0; i < 160; i++ {
		prefix := "src/components/"
		if i == 0 || i == 159 {
			prefix += strings.Repeat("nested_test_fixtures/", 12)
		}
		fmt.Fprintf(&pytest, "%stest_pipeline_%03d.py::test_component_state PASSED [%3d%%]\n", prefix, i, (i+1)*100/160)
		fmt.Fprintf(&vitest, " ✓ %swidget_%03d_pipeline_state.test.ts (12ms)\n", prefix, i)
	}
	pytest.WriteString("=== 160 passed in 0.42s ===\n")
	vitest.WriteString("\n Test Files  160 passed (160)\n      Tests  320 passed (320)\n")

	for _, tc := range []struct {
		name, original, summary, writer string
		routed                          bool
	}{
		{"pytest", pytest.String(), "160 passed in 0.42s", "claude|compact", false},
		{"vitest", vitest.String(), "320 passed (320)", "codex|compact", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, workspace := filepath.Join(t.TempDir(), "store"), t.TempDir()
			sessionID := strings.Repeat("a", 32)
			open := func(id, writer string) *Store {
				t.Helper()
				s, err := OpenOrCreate(root, workspace, id, writer, "hc-hooks show")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = s.Close() })
				return s
			}
			project := func(s *Store, callID, input string) string {
				t.Helper()
				var view string
				var err error
				if tc.routed {
					view, err = s.ProjectRoutedWithPolicy(callID, "auto", input, compact.DefaultCostPolicy())
				} else {
					view, err = s.ProjectAuto(callID, input)
				}
				if err != nil {
					t.Fatal(err)
				}
				return view
			}

			s := open(sessionID, tc.writer)
			first := project(s, "first", tc.original)
			repeated := project(s, "second", tc.original)
			source, duplicate := s.data.Decisions["first"], s.data.Decisions["second"]
			if source.Kind != compact.PassingGroupsV1 {
				t.Fatalf("passing codec was not pinned: %s", source.Kind)
			}
			if first == tc.original || !strings.Contains(repeated, "identical to an earlier passing test result") ||
				!strings.Contains(repeated, tc.summary) || !strings.Contains(repeated, "hc-hooks show "+source.ID) ||
				duplicate.Original != tc.original {
				t.Fatalf("expected source plus short repeat view: first=%d repeat=%q", len(first), repeated)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			s = open(sessionID, tc.writer)
			for _, id := range []string{source.ID, duplicate.ID} {
				if got, err := s.Show(id); err != nil || got != tc.original {
					t.Fatalf("recovery failed for %s: bytes=%d err=%v", id, len(got), err)
				}
			}
			if project(s, "first", tc.original) != first || project(s, "second", repeated) != repeated {
				t.Fatal("reopen changed prior presentations")
			}
			if _, err := s.ProjectAuto("second", "different input"); !errors.Is(err, ErrDiverged) {
				t.Fatalf("changed input replay: %v", err)
			}
			if err := s.VerifyPersisted(); err != nil {
				t.Fatal(err)
			}
			duplicate.View += "tampered"
			s.data.Decisions["second"] = duplicate
			if _, err := s.Show(duplicate.ID); err == nil {
				t.Fatal("recovery accepted a tampered repeat view")
			}

			other := open(strings.Repeat("b", 32), tc.writer)
			if view := project(other, "second", tc.original); strings.Contains(view, "identical to an earlier passing test result") {
				t.Fatal("reused a result across sessions")
			}
			for _, callID := range []string{"failed-1", "failed-2"} {
				view, err := other.ProjectKind(callID, "failing-test", tc.original)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(view, "identical to an earlier passing test result") {
					t.Fatal("deduplicated a failed command with passing stdout")
				}
			}
			mixed := tc.original + "warning: preserve this diagnostic\n"
			project(other, "mixed-1", mixed)
			if view := project(other, "mixed-2", mixed); strings.Contains(view, "identical to an earlier passing test result") || !strings.Contains(view, "warning: preserve this diagnostic") {
				t.Fatal("deduplicated output with a diagnostic")
			}
			controlled := strings.ReplaceAll(tc.original, "pipeline", "pipe\x1bline")
			if project(other, "control-1", controlled) == controlled {
				t.Fatal("control fixture did not produce an existing folded view")
			}
			if view := project(other, "control-2", controlled); strings.Contains(view, "identical to an earlier passing test result") {
				t.Fatal("deduplicated output with a control byte")
			}
			observe := open(strings.Repeat("c", 32), "claude|observe")
			project(observe, "first", tc.original)
			if view := project(observe, "second", tc.original); strings.Contains(view, "identical to an earlier passing test result") {
				t.Fatal("deduplicated output outside compact mode")
			}
		})
	}
}
