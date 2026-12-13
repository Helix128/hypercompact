package compact

import (
	"fmt"
	"strings"
	"testing"
)

func TestPassingGroups(t *testing.T) {
	var py, js strings.Builder
	py.WriteString("============================= test session starts ==============================\nplatform linux -- Python 3.12.0, pytest-8.0.0\nrootdir: /project\ncollected 140 items\n\n")
	for i := 0; i < 140; i++ {
		fmt.Fprintf(&py, "tests/test_pipeline_%d.py::test_step_%03d PASSED [%3d%%]\n", i/20, i, (i+1)*100/140)
	}
	py.WriteString("============================== 140 passed in 0.42s =============================\n")
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&js, " ✓ src/components/widget_%03d.test.ts (12ms)\n", i)
	}
	js.WriteString("\n Test Files  120 passed (120)\n      Tests  360 passed (360)\n")
	for _, tc := range []struct{ input, want string }{{py.String(), "[000..019]"}, {js.String(), "[000..119]"}} {
		got, ok := PassingGroups(tc.input, "abc", "")
		if !ok || !strings.Contains(got, tc.want) || !strings.Contains(got, "hypercomp show abc") {
			t.Fatalf("projection: %v\n%s", ok, got)
		}
		if _, ok := PassingSummary(tc.input); !ok {
			t.Fatal("summary rejected")
		}
	}
	for _, bad := range []string{strings.Replace(py.String(), "140 passed", "139 passed", 1), strings.Replace(py.String(), "PASSED", "FAILED", 1), py.String() + "warning: diagnostic\n", strings.Replace(js.String(), "360 passed (360)", "360 passed (361)", 1), strings.Replace(py.String(), "collected 140", "collected 141", 1)} {
		if _, ok := PassingGroups(bad, "id", ""); ok {
			t.Fatal("accepted invalid suite")
		}
		if _, ok := PassingSummary(bad); ok {
			t.Fatal("accepted invalid summary")
		}
	}
}
