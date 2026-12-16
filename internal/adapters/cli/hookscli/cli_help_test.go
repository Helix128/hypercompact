package hookscli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"hypercompact/internal/adapters/runner"
)

func runHooks(args ...string) (string, string, error) {
	var out, errOut bytes.Buffer
	err := Run(context.Background(), args, strings.NewReader(""), &out, &errOut)
	return out.String(), errOut.String(), err
}

func TestSubcommandHelpExitsZero(t *testing.T) {
	for _, verb := range []string{"status", "install", "uninstall", "doctor", "show", "search", "around", "facts", "stats", "sessions", "handle", "exec"} {
		for _, flagName := range []string{"--help", "-h"} {
			out, _, err := runHooks(verb, flagName)
			if err != nil {
				t.Fatalf("%s %s: %v", verb, flagName, err)
			}
			if !strings.Contains(out, "Usage:") {
				t.Fatalf("%s %s: no help: %q", verb, flagName, out)
			}
		}
	}
}

func TestHelpAfterDoubleDashIsNotHelp(t *testing.T) {
	if wantsHelp("search", []string{"REF", "--", "--help"}) {
		t.Fatal("--help after -- must be a query")
	}
	if wantsHelp("exec", []string{"--agent", "codex", "--", "cmd", "--help"}) {
		t.Fatal("--help in exec payload must not be help")
	}
}

func TestErrorWording(t *testing.T) {
	_, errOut, err := runHooks("bogus")
	var ee *runner.ExitError
	if !errors.As(err, &ee) || ee.Code != 2 || !strings.Contains(errOut, `unknown command "bogus"; see hypercomp --help`) {
		t.Fatalf("err=%v stderr=%q", err, errOut)
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"uninstall"}, "specify target: claude, codex, agy, opencode, or all"},
		{[]string{"uninstall", "nope"}, `unknown target "nope"`},
		{[]string{"handle", "claude", "--mode", "x"}, "--mode must be observe or compact"},
		{[]string{"show", "REF", "--lines"}, "--lines requires a value"},
		{[]string{"show", "REF", "--dir", ""}, "--dir requires a value"},
		{[]string{"show"}, "usage: hypercomp show"},
	}
	for _, c := range cases {
		_, _, err := runHooks(c.args...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: got %v, want %q", c.args, err, c.want)
		}
	}
}
