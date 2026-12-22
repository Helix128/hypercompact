package hookscli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"hypercompact/internal/adapters/runner"
)

// The names that a failing test run's view leaves out are in the stored output.
func TestFailingRunWithoutPassedNamesComesBackWhole(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX make shim fixture")
	}
	var run strings.Builder
	for i := range 600 {
		fmt.Fprintf(&run, "--- PASS: TestCase%04d (0.00s)\n", i)
	}
	run.WriteString("--- FAIL: TestBroken (0.00s)\n    a_test.go:9: broken\nFAIL\n")
	bin := t.TempDir()
	t.Setenv("HC_HOOKS_STATE_DIR", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	output := filepath.Join(bin, "run.txt")
	for name, text := range map[string]string{"run.txt": run.String(), "make": "#!/bin/sh\ncat '" + output + "'\nexit 1\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var view, errOut, back bytes.Buffer
	_ = runner.Exec([]string{"--agent", "claude", "--session", "0123456789abcdef0123456789abcdef", "--call-id", "names", "--mode", "compact", "--shell", "--", "make test"}, &view, &errOut)
	id := regexp.MustCompile(`show (\S+) --lines`).FindStringSubmatch(view.String())
	if id == nil || strings.Contains(view.String(), "~ TestCase") {
		t.Fatalf("view: %.600q %s", view.String(), errOut.String())
	}
	if err := Run(context.Background(), []string{"show", id[1]}, strings.NewReader(""), &back, &errOut); err != nil || back.String() != run.String() {
		t.Fatalf("err=%v, got %d bytes of %d", err, back.Len(), run.Len())
	}
}
