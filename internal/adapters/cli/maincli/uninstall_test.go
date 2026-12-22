package maincli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hypercompact/internal/adapters/release"
	"hypercompact/internal/adapters/runner"
)

// sandbox points every location uninstall reads or deletes at a fresh folder.
type sandbox struct{ home, bin, exe, state string }

func newSandbox(t *testing.T) sandbox {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := sandbox{home: filepath.Join(root, "home"), bin: filepath.Join(root, "bin"), state: filepath.Join(root, "state")}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, s.home)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("XDG_STATE_HOME", s.state)
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "HC_HOOKS_STATE_DIR", "HC_CODEX_STATE_DIR"} {
		t.Setenv(name, "")
	}
	s.exe = filepath.Join(s.bin, release.ExecutableName())
	writeFile(t, s.exe)
	orig := executable
	executable = func() (string, error) { return s.exe, nil }
	t.Cleanup(func() { executable = orig })
	return s
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func asTerminal(t *testing.T) {
	orig := interactive
	interactive = func(any) bool { return true }
	t.Cleanup(func() { interactive = orig })
}

func uninstall(in string, args ...string) (string, int, error) {
	var out, errOut bytes.Buffer
	err := Run(context.Background(), append([]string{"uninstall"}, args...), strings.NewReader(in), &out, &errOut)
	code := 0
	var exit *runner.ExitError
	if errors.As(err, &exit) {
		code = exit.Code
	} else if err != nil {
		code = 1
	}
	return out.String() + errOut.String(), code, err
}

const sessionID = "0123456789abcdef0123456789abcdef"

// stored creates one session in each place Hypercompact stores data.
func stored(t *testing.T, hooks, codex string) []string {
	t.Helper()
	var files []string
	for _, dir := range []string{
		filepath.Join(hooks, "claude", sessionID), filepath.Join(hooks, "codex", sessionID),
		filepath.Join(hooks, "agy", sessionID), filepath.Join(hooks, "opencode", sessionID),
		filepath.Join(codex, sessionID), filepath.Join(codex, ".expired-"+sessionID),
	} {
		for _, name := range []string{"lock", "meta.json", "state.json", "state.json.corrupt", ".retired", ".session-1"} {
			files = append(files, filepath.Join(dir, name))
			writeFile(t, files[len(files)-1])
		}
	}
	return files
}

func TestUninstallQuestionAndHelpNameFourClients(t *testing.T) {
	s := newSandbox(t)
	asTerminal(t)
	question, code, _ := uninstall("n\n")
	if code != 1 || !exists(s.exe) {
		t.Fatalf("declining: code=%d", code)
	}
	help, _, _ := uninstall("", "--help")
	var top bytes.Buffer
	if err := Run(context.Background(), []string{"--help"}, strings.NewReader(""), &top, &top); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Claude Code", "Codex CLI", "Antigravity", "OpenCode"} {
		for what, text := range map[string]string{"question": question, "help": help, "top help": top.String()} {
			if !strings.Contains(text, name) {
				t.Errorf("%s does not name %s:\n%s", what, name, text)
			}
		}
	}
	if !strings.Contains(question, "are kept") || !strings.Contains(help, "--purge") {
		t.Errorf("question:\n%s\nhelp:\n%s", question, help)
	}
}

func TestUninstallKeepsStoredDataAndNamesFolder(t *testing.T) {
	s := newSandbox(t)
	folder := filepath.Join(s.state, "hypercompact")
	files := stored(t, filepath.Join(folder, "hooks"), filepath.Join(folder, "codex"))
	out, code, err := uninstall("", "--yes")
	if code != 0 || exists(s.exe) {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "were kept in "+folder+".") {
		t.Fatalf("folder not named:\n%s", out)
	}
	for _, f := range files {
		if !exists(f) {
			t.Fatalf("deleted without --purge: %s", f)
		}
	}
}

func TestUninstallPurge(t *testing.T) {
	s := newSandbox(t)
	folder := filepath.Join(s.state, "hypercompact")
	files := stored(t, filepath.Join(folder, "hooks"), filepath.Join(folder, "codex"))
	asTerminal(t)
	question, code, _ := uninstall("n\n", "--purge")
	if code != 1 || !strings.Contains(question, "deleted too") || !exists(files[0]) || !exists(s.exe) {
		t.Fatalf("declining: code=%d\n%s", code, question)
	}
	out, code, err := uninstall("y\n", "--purge")
	if code != 0 || exists(s.exe) {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	if exists(folder) {
		t.Fatalf("%s remains:\n%s", folder, out)
	}
}

func TestUninstallPurgeDeletesOnlyStoredDataAndFollowsNoLink(t *testing.T) {
	s := newSandbox(t)
	mine := filepath.Join(filepath.Dir(s.state), "mine")
	codex := filepath.Join(filepath.Dir(s.state), "codexstate")
	t.Setenv("HC_HOOKS_STATE_DIR", mine)
	t.Setenv("HC_CODEX_STATE_DIR", codex)
	files := stored(t, mine, codex)
	outside := filepath.Join(filepath.Dir(s.state), "outside")
	keep := []string{
		filepath.Join(mine, "notes.txt"),
		filepath.Join(mine, "photos", "state.json"),
		filepath.Join(mine, "claude", "notes.txt"),
		filepath.Join(mine, "claude", sessionID, "notes.txt"),
		filepath.Join(outside, "state.json"),
		filepath.Join(outside, sessionID, "state.json"),
	}
	for _, f := range keep {
		writeFile(t, f)
	}
	other := strings.Repeat("a", 32)
	links := map[string]string{
		filepath.Join(codex, other):                        outside,
		filepath.Join(mine, "claude", sessionID, "linked"): outside,
	}
	for link, target := range links {
		if err := os.Symlink(target, link); err != nil {
			t.Skip("links unavailable:", err)
		}
	}
	out, code, err := uninstall("", "--yes", "--purge")
	if code != 0 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	for _, f := range files {
		if exists(f) {
			t.Errorf("stored file remains: %s", f)
		}
	}
	for _, f := range keep {
		if !exists(f) {
			t.Errorf("deleted a file Hypercompact does not store: %s", f)
		}
	}
	for link := range links {
		if !exists(link) {
			t.Errorf("removed a link: %s", link)
		}
	}
	if !exists(codex) {
		t.Error("removed the folder the variable points at")
	}
}

func TestUninstallPurgeLeavesLinkedFolderAlone(t *testing.T) {
	s := newSandbox(t)
	real := filepath.Join(filepath.Dir(s.state), "real")
	link := filepath.Join(filepath.Dir(s.state), "link")
	files := stored(t, real, filepath.Join(filepath.Dir(s.state), "none"))
	if err := os.Symlink(real, link); err != nil {
		t.Skip("links unavailable:", err)
	}
	t.Setenv("HC_HOOKS_STATE_DIR", link)
	out, code, _ := uninstall("", "--yes", "--purge")
	if code != 1 || !exists(files[0]) || !strings.Contains(out, "left alone") {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

func TestUninstallRefusals(t *testing.T) {
	for _, args := range [][]string{
		{"claude", "--purge"},
		{"opencode", "--yes", "--purge"},
		{"--purge", "--scope", "project", "--yes"},
		{"all", "--scope=project", "--purge", "--yes"},
		{"nope", "--yes"},
		{"all", "nope", "--yes"},
		{"--yes", "--bogus"},
	} {
		s := newSandbox(t)
		files := stored(t, filepath.Join(s.state, "hypercompact", "hooks"), filepath.Join(s.state, "hypercompact", "codex"))
		out, code, err := uninstall("", args...)
		if code == 0 || !exists(s.exe) || !exists(files[0]) || strings.Contains(out, "uninstalled ") {
			t.Errorf("%v: code=%d err=%v\n%s", args, code, err, out)
		}
	}
}

func TestUninstallWithoutTerminalNeedsYes(t *testing.T) {
	for _, args := range [][]string{nil, {"all"}, {"--purge"}} {
		s := newSandbox(t)
		var out bytes.Buffer
		if err := Run(context.Background(), []string{"install", "claude"}, strings.NewReader(""), &out, &out); err != nil {
			t.Fatal(err)
		}
		settings := filepath.Join(s.home, ".claude", "settings.json")
		before, err := os.ReadFile(settings)
		if err != nil {
			t.Fatal(err)
		}
		msg, code, _ := uninstall("y\n", args...)
		after, _ := os.ReadFile(settings)
		if code == 0 || !exists(s.exe) || !bytes.Equal(before, after) || !strings.Contains(msg, "--yes") {
			t.Fatalf("%v: code=%d\n%s", args, code, msg)
		}
	}
}

func TestUninstallClientFailureKeepsProgramAndData(t *testing.T) {
	s := newSandbox(t)
	var out bytes.Buffer
	if err := Run(context.Background(), []string{"install", "all"}, strings.NewReader(""), &out, &out); err != nil {
		t.Fatal(err)
	}
	// A settings file that cannot be parsed is the first client to fail.
	if err := os.WriteFile(filepath.Join(s.home, ".claude", "settings.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := stored(t, filepath.Join(s.state, "hypercompact", "hooks"), filepath.Join(s.state, "hypercompact", "codex"))
	msg, code, _ := uninstall("", "--yes", "--purge")
	if code != 1 || !exists(s.exe) || !exists(files[0]) {
		t.Fatalf("code=%d\n%s", code, msg)
	}
	for _, want := range []string{"Could not remove the Claude Code setup", "uninstalled codex", "uninstalled agy", "uninstalled opencode", "was not removed"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q:\n%s", want, msg)
		}
	}
	msg, code, _ = uninstall("", "claude")
	if code != 1 || !strings.Contains(msg, "Could not remove the Claude Code setup") {
		t.Fatalf("single client: code=%d\n%s", code, msg)
	}
}

func TestUninstallProgramFailureKeepsData(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX folder permissions")
	}
	s := newSandbox(t)
	files := stored(t, filepath.Join(s.state, "hypercompact", "hooks"), filepath.Join(s.state, "hypercompact", "codex"))
	if err := os.Chmod(s.bin, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.bin, 0o700) })
	msg, code, _ := uninstall("", "--yes", "--purge")
	if code != 1 || !exists(files[0]) || strings.Contains(msg, "Removed hypercomp") {
		t.Fatalf("code=%d\n%s", code, msg)
	}
}
