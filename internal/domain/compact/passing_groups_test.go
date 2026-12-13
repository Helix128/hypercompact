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
	for _, total := range []string{"00", "119", "999999999999999999999"} {
		bad := strings.Replace(js.String(), "360 passed (360)", total+" passed ("+total+")", 1)
		if _, ok := PassingSummary(bad); ok {
			t.Fatalf("accepted impossible Vitest total %s", total)
		}
	}
}

func TestPassingGroupsRealOutputs(t *testing.T) {
	var js strings.Builder
	js.WriteString(" RUN  v3.2.4 /project\n\n")
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&js, " ✓ src/组件_%03d.test.ts (2 tests) 5ms\n", i)
	}
	js.WriteString(" ✓ src/其他.test.ts (1 test) 1ms\n\n Test Files  21 passed (21)\n      Tests  41 passed (41)\n   Start at  12:34:56\n   Duration  1.25s (transform 1ms, setup 0ms, collect 2ms, tests 3ms, environment 4ms, prepare 5ms)\n")
	out, ok := PassingGroups(js.String(), "id", "")
	if !ok || !strings.Contains(out, "[000..019]") {
		t.Fatalf("real Vitest: %v %s", ok, out)
	}
	for _, bad := range []string{strings.Replace(js.String(), "41 passed (41)", "42 passed (42)", 1), strings.Replace(js.String(), "5ms", "5..2ms", 1), strings.Replace(js.String(), "1.25s", "1..25s", 1)} {
		if _, ok := PassingSummary(bad); ok {
			t.Fatal("invalid Vitest accepted")
		}
	}
	py := "============================= test session starts ==============================\nplatform linux -- Python 3.12.14, pytest-9.2.0\ncachedir: .pytest_cache\nrootdir: /project\ncollecting ... collected 1 item\n\ntest_service.py::test_é PASSED [100%]\n\n============================= 1 passed in 0.06s =============================\n"
	if _, ok := PassingSummary(py); !ok {
		t.Fatal("real pytest rejected")
	}
	if _, ok := PassingSummary(strings.Replace(py, "/project", "/tmp/collected ", 1)); !ok {
		t.Fatal("collection validation misread a root directory")
	}
	for _, bad := range []string{
		strings.Replace(py, "/project", "/project\x1b[2J", 1),
		strings.Replace(py, "test_service.py", "test_\x00service.py", 1),
		strings.Replace(js.String(), "src/组件_", "src/\x1b[2J组件_", 1),
	} {
		if _, ok := PassingSummary(bad); ok {
			t.Fatal("accepted terminal control bytes")
		}
	}
	if _, ok := PassingSummary(strings.Replace(py, "100%", "999%", 1)); ok {
		t.Fatal("invalid progress accepted")
	}
	if _, ok := PassingSummary(strings.Replace(py, "0.06s", "0..06s", 1)); ok {
		t.Fatal("invalid duration accepted")
	}
	if got := commonPrefix("test_é", "test_ê"); got != len("test_") {
		t.Fatalf("split rune: %d", got)
	}
}

func TestVitestFiveFooter(t *testing.T) {
	input := "\n RUN  v5.1.2 /project\n\n ✓ src/test.js (1 test) 0ms\n\n Test Files  1 passed (1)\n      Tests  1 passed (1)\n   Start at  22:44:31\n   Duration  312ms (import 48%, transform 41%, tests 8%, worker 2%)\n\n"
	if _, ok := PassingSummary(input); !ok {
		t.Fatal("Vitest 5 rejected")
	}
	if _, ok := PassingSummary(strings.Replace(input, "import 48%", "import 999%", 1)); ok {
		t.Fatal("invalid footer accepted")
	}
}
