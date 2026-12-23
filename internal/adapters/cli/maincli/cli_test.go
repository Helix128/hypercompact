package maincli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"hypercompact/internal/adapters/installer"
	"hypercompact/internal/adapters/release"
	"hypercompact/internal/adapters/runner"
)

func TestHelpAndVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), []string{"--help"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Usage: hypercomp <command>") {
		t.Fatalf("unexpected help output: %s", out.String())
	}

	origVersion := Version
	Version = "v0.2.1-test"
	defer func() { Version = origVersion }()

	out.Reset()
	if err := Run(context.Background(), []string{"--version"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if out.String() != "hypercomp v0.2.1-test\n" {
		t.Fatalf("got %q", out.String())
	}
}

func TestUnknownCommandReturnsExit2(t *testing.T) {
	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"bogus"}, strings.NewReader(""), &out, &errOut)
	var exitErr *runner.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 2 {
		t.Fatalf("expected exit 2, got %v", err)
	}
	if !strings.Contains(errOut.String(), `unknown command "bogus"`) {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestInstallAndUninstallRouting(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	var out, errOut bytes.Buffer
	// Non-interactive install defaults to all.
	if err := Run(context.Background(), []string{"install", "--scope", "user"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	for _, agent := range []string{"claude", "codex", "agy"} {
		if !strings.Contains(out.String(), "installed "+agent) {
			t.Fatalf("expected %s installed in %s", agent, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "hooks.json")); err != nil {
		t.Fatalf("expected Codex hooks in the temporary home: %v", err)
	}

	// Uninstall single target does not prompt.
	out.Reset()
	if err := Run(context.Background(), []string{"uninstall", "claude", "--scope", "user"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("uninstall claude failed: %v", err)
	}
	if !strings.Contains(out.String(), "uninstalled claude") {
		t.Fatalf("unexpected uninstall output: %s", out.String())
	}
}

func TestUninstallAllPromptAndLegacyCleanup(t *testing.T) {
	newSandbox(t)
	asTerminal(t)
	binDir := t.TempDir()
	fakeExe := filepath.Join(binDir, release.ExecutableName())
	for _, name := range []string{release.ExecutableName(), "hc-hooks", "hc-proxy", "hc-claude"} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte("stub"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	origExe := executable
	executable = func() (string, error) { return fakeExe, nil }
	defer func() { executable = origExe }()

	// Declining prompt cancels with exit 1 and leaves binaries intact.
	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"uninstall"}, strings.NewReader("n\n"), &out, &errOut)
	var exitErr *runner.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 1 {
		t.Fatalf("expected exit 1 on cancel, got %v", err)
	}
	if _, statErr := os.Stat(fakeExe); statErr != nil {
		t.Fatalf("expected hypercomp to remain after cancel: %v", statErr)
	}

	// --yes skips prompt and removes hypercomp + legacy binaries.
	out.Reset()
	if err := Run(context.Background(), []string{"uninstall", "-y"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("uninstall -y failed: %v", err)
	}
	for _, name := range []string{release.ExecutableName(), "hc-hooks", "hc-proxy", "hc-claude"} {
		if _, statErr := os.Stat(filepath.Join(binDir, name)); !os.IsNotExist(statErr) {
			t.Fatalf("expected %s removed, stat err=%v", name, statErr)
		}
	}
}

func TestClientSubcommandsAndStubLaunch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Stub lookPath and execCommand so no real AI client is ever launched.
	origLook := lookPath
	origExec := execCommand
	defer func() {
		lookPath = origLook
		execCommand = origExec
	}()

	lookPath = func(file string) (string, error) {
		if file == "claude" || file == "codex" || file == "agy" {
			return "/stub/bin/" + file, nil
		}
		return "", errors.New("not found")
	}

	var seenBin string
	var seenArgs []string
	var started *exec.Cmd
	execCommand = func(ctx context.Context, name string, arg ...string) *exec.Cmd {
		seenBin = name
		seenArgs = append([]string(nil), arg...)
		started = exec.CommandContext(ctx, testBin, "-test.run=^$")
		return started
	}
	// The mark an outer launch left must not reach a client started without hooks.
	mark := installer.LauncherEnv + "=1"
	t.Setenv(installer.LauncherEnv, "1")
	for _, c := range []struct {
		args []string
		want bool
	}{{[]string{"claude"}, false}, {[]string{"claude", "--model", "sonnet"}, false}, {[]string{"claude", "--mode", "observe"}, true}} {
		if err := Run(context.Background(), c.args, strings.NewReader(""), io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(started.Env, mark); got != c.want {
			t.Fatalf("%v: launcher mark %v", c.args, got)
		}
	}

	var out, errOut bytes.Buffer
	if err := Run(context.Background(), []string{"claude", "--mode", "compact", "--model", "sonnet", "--", "-p", "hi"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("claude stub launch failed: %v", err)
	}
	if seenBin != "/stub/bin/claude" {
		t.Fatalf("unexpected bin %q", seenBin)
	}
	joined := strings.Join(seenArgs, " ")
	if !strings.Contains(joined, "--model sonnet") || !strings.Contains(joined, "--settings") || !strings.Contains(joined, "handle claude --mode compact") {
		t.Fatalf("unexpected claude args: %v", seenArgs)
	}
	var settings struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Command string }
		}
	}
	if err := json.Unmarshal([]byte(seenArgs[slices.Index(seenArgs, "--settings")+1]), &settings); err != nil {
		t.Fatal(err)
	}
	for event, matcher := range map[string]string{"SessionStart": "compact", "PostToolUseFailure": "Bash"} {
		groups := settings.Hooks[event]
		if len(groups) != 1 || groups[0].Matcher != matcher || len(groups[0].Hooks) != 1 || !strings.Contains(groups[0].Hooks[0].Command, "handle claude --mode compact") {
			t.Fatalf("temporary Claude settings for %s: %+v", event, groups)
		}
	}

	out.Reset()
	if err := Run(context.Background(), []string{"proxy", "--help"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("proxy --help failed: %v", err)
	}
	if !strings.Contains(out.String(), "hypercomp proxy") && !strings.Contains(out.String(), "hypercomp codex") {
		t.Fatalf("unexpected proxy help: %s", out.String())
	}

	out.Reset()
	if err := Run(context.Background(), []string{"hooks", "--help"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("hooks --help failed: %v", err)
	}
	if !strings.Contains(out.String(), "hypercomp") {
		t.Fatalf("unexpected hooks help: %s", out.String())
	}

	// Missing agy binary exits 127.
	lookPath = func(string) (string, error) { return "", errors.New("missing") }
	err = Run(context.Background(), []string{"agy"}, strings.NewReader(""), &out, &errOut)
	var exitErr *runner.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 127 {
		t.Fatalf("expected exit 127 for missing agy, got %v", err)
	}
}

func TestHelpExitsZeroAndUninstallFlagsOnly(t *testing.T) {
	for _, args := range [][]string{{"uninstall", "--help"}, {"show", "--help"}, {"status", "--help"}, {"version", "--help"}, {"hooks", "install", "-h"}} {
		var out, errOut bytes.Buffer
		if err := Run(context.Background(), args, strings.NewReader(""), &out, &errOut); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(out.String(), "Usage:") {
			t.Fatalf("%v: no help: %q", args, out.String())
		}
	}

	// Flags alone must not reach the confirmation/delete-binary path.
	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"uninstall", "--scope", "project"}, strings.NewReader("y\n"), &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "specify target") || strings.Contains(out.String(), "Continue?") {
		t.Fatalf("err=%v out=%q", err, out.String())
	}
}

func TestMissingValueAndUnknownCommandWording(t *testing.T) {
	var out, errOut bytes.Buffer
	err := Run(context.Background(), []string{"claude", "--mode"}, strings.NewReader(""), &out, &errOut)
	var ee *runner.ExitError
	if !errors.As(err, &ee) || ee.Code != 2 || !strings.Contains(errOut.String(), "--mode requires a value") {
		t.Fatalf("err=%v stderr=%q", err, errOut.String())
	}
	errOut.Reset()
	err = Run(context.Background(), []string{"status", "bogus-cmd-x"}, strings.NewReader(""), &out, &errOut)
	_ = err
	errOut.Reset()
	err = Run(context.Background(), []string{"hooks", "bogus"}, strings.NewReader(""), &out, &errOut)
	if !errors.As(err, &ee) || ee.Code != 2 || !strings.Contains(errOut.String(), `unknown command "bogus"`) {
		t.Fatalf("hooks bogus: err=%v stderr=%q", err, errOut.String())
	}
}
