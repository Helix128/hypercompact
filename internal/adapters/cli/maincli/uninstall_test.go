package maincli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hypercompact/internal/adapters/installer"
	"hypercompact/internal/adapters/release"
	"hypercompact/internal/adapters/runner"
	fs "hypercompact/internal/adapters/storage/fs"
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

// stored creates one real session in each place Hypercompact stores data, plus
// the leftovers a session folder can hold. The lock file of each comes first.
func stored(t *testing.T, hooks, codex string) []string {
	t.Helper()
	var files []string
	for _, root := range []string{
		filepath.Join(hooks, "claude"), filepath.Join(hooks, "codex"),
		filepath.Join(hooks, "agy"), filepath.Join(hooks, "opencode"), codex, codex,
	} {
		store, err := fs.OpenOrCreate(root, ".", sessionID, "test", "hypercomp show")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(root, sessionID)
		for _, name := range []string{"state.json.corrupt", ".retired", ".session-1"} {
			writeFile(t, filepath.Join(dir, name))
		}
		// The first of the two codex sessions becomes a retired one.
		if root == codex && !exists(filepath.Join(codex, ".expired-"+sessionID)) {
			retired := filepath.Join(codex, ".expired-"+sessionID)
			if err := os.Rename(dir, retired); err != nil {
				t.Fatal(err)
			}
			dir = retired
		}
		for _, name := range []string{"lock", "meta.json", "state.json", "state.json.corrupt", ".retired", ".session-1"} {
			files = append(files, filepath.Join(dir, name))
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
	for _, left := range []string{filepath.Join(codex, other), filepath.Join(mine, "claude", sessionID)} {
		if !strings.Contains(out, "\n  "+left+"\n") {
			t.Errorf("not reported as left: %s\n%s", left, out)
		}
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
	if code != 1 || !exists(files[0]) || !strings.Contains(out, "left alone") || !strings.Contains(out, "delete it yourself") {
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

func TestUninstallPurgeLeavesLookAlikes(t *testing.T) {
	s := newSandbox(t)
	codex := filepath.Join(filepath.Dir(s.state), "codexstate")
	t.Setenv("HC_CODEX_STATE_DIR", codex)
	if err := os.MkdirAll(codex, 0o700); err != nil {
		t.Fatal(err)
	}
	meta := `{"version":1,"expires":"2030-01-01T00:00:00Z"}`
	lookAlikes := []struct {
		mode  os.FileMode
		files map[string]string
	}{
		{0o755, map[string]string{"meta.json": "mine", "state.json": "mine"}},
		{0o755, nil},
		{0o700, nil},
		{0o700, map[string]string{"lock": ""}},
		{0o700, map[string]string{"meta.json": "{}", "state.json": "{}"}},
		{0o700, map[string]string{"meta.json": meta}},
		{0o700, map[string]string{"state.json": `{"version":2}`, ".session-1": "mine"}},
	}
	var dirs, files []string
	for i, l := range lookAlikes {
		dir := filepath.Join(codex, strings.Repeat(string(rune('1'+i)), 32))
		if err := os.Mkdir(dir, l.mode); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
		for name, body := range l.files {
			path := filepath.Join(dir, name)
			perm := os.FileMode(0o600)
			if l.mode == 0o755 {
				perm = 0o644
			}
			if err := os.WriteFile(path, []byte(body), perm); err != nil {
				t.Fatal(err)
			}
			files = append(files, path)
		}
	}
	out, code, err := uninstall("", "--yes", "--purge")
	if code != 0 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	for _, path := range append(files, dirs...) {
		if !exists(path) {
			t.Errorf("deleted: %s", path)
		}
	}
	for _, dir := range dirs {
		if !strings.Contains(out, "\n  "+dir+"\n") {
			t.Errorf("not reported as left: %s\n%s", dir, out)
		}
	}
}

func TestUninstallWrongScopeSaysSoOnce(t *testing.T) {
	for _, args := range [][]string{{"--scope", "bogus"}, {"all", "--scope", "bogus"}, {"claude", "--scope=bogus"}, {"--yes", "--scope", "bogus"}} {
		s := newSandbox(t)
		asTerminal(t)
		out, code, err := uninstall("y\n", args...)
		if code == 0 || out != "" || err == nil || !strings.Contains(err.Error(), "--scope") || !exists(s.exe) {
			t.Errorf("%v: code=%d err=%v\n%s", args, code, err, out)
		}
	}
}

func TestUninstallNamesKnownFoldersOnce(t *testing.T) {
	s := newSandbox(t)
	shared := filepath.Join(filepath.Dir(s.state), "shared")
	t.Setenv("HC_HOOKS_STATE_DIR", shared)
	t.Setenv("HC_CODEX_STATE_DIR", shared)
	out, _, _ := uninstall("", "--yes")
	if !strings.Contains(out, "were kept in "+shared+".") {
		t.Errorf("shared folder:\n%s", out)
	}
	newSandbox(t)
	t.Setenv("HC_HOOKS_STATE_DIR", shared)
	t.Setenv("HC_CODEX_STATE_DIR", "relative")
	out, _, _ = uninstall("", "--yes")
	if !strings.Contains(out, "were kept in "+shared+".") {
		t.Errorf("relative codex folder:\n%s", out)
	}
}

func TestUninstallSuggestsMovingOwnOpenCodePlugin(t *testing.T) {
	newSandbox(t)
	plugin := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "opencode", "plugins", "hypercompact.js")
	writeFile(t, plugin)
	out, code, _ := uninstall("", "opencode")
	if code != 1 || !exists(plugin) || !strings.Contains(out, "move it somewhere else") {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

func TestUninstallSaysAnEditedHookWillFailOnlyWhenTheProgramGoes(t *testing.T) {
	for _, c := range []struct {
		args []string
		gone bool
	}{{[]string{"--yes"}, true}, {[]string{"claude"}, false}} {
		s := newSandbox(t)
		settings := filepath.Join(s.home, ".claude", "settings.json")
		writeFile(t, settings)
		command, _ := json.Marshal(s.exe + " handle claude")
		if err := os.WriteFile(settings, []byte(`{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":`+string(command)+`}]}]}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		out, code, err := uninstall("", c.args...)
		if code != 0 {
			t.Fatalf("%v: %v\n%s", c.args, err, out)
		}
		if !strings.Contains(out, "it was edited") || strings.Contains(out, "will fail until you remove it, because hypercomp is gone") != c.gone || exists(s.exe) == c.gone {
			t.Errorf("%v:\n%s", c.args, out)
		}
	}
}

func TestUninstallClaimsFailureOnlyForEntriesThatStartTheProgram(t *testing.T) {
	const claim = "will fail until you remove it, because hypercomp is gone"
	for name, c := range map[string]struct {
		command func(exe string) string
		claimed bool
	}{
		"the program":    {func(exe string) string { return exe }, true},
		"bare name":      {func(string) string { return "hypercomp" }, true},
		"own server":     {func(string) string { return "/opt/my-own-server" }, false},
		"wrapper":        {func(exe string) string { return exe + "-wrapper" }, false},
		"other location": {func(string) string { return "/x/hypercomp" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			for agent, file := range map[string]string{"codex": filepath.Join(".codex", "config.toml"), "claude": ".claude.json"} {
				s := newSandbox(t)
				command, _ := json.Marshal(c.command(s.exe))
				text := `{"mcpServers": {"hypercompact-skills": {"command": ` + string(command) + `, "args": ["serve"]}}}`
				if agent == "codex" {
					text = "[mcp_servers.hypercompact-skills]\ncommand = " + string(command) + "\nargs = [\"serve\"]\n"
				}
				path := filepath.Join(s.home, file)
				writeFile(t, path)
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
				out, code, err := uninstall("", "--yes")
				if code != 0 {
					t.Fatalf("%s: %v\n%s", agent, err, out)
				}
				if !strings.Contains(out, path+": it was edited") || strings.Contains(out, claim) != c.claimed {
					t.Errorf("%s:\n%s", agent, out)
				}
			}
		})
	}
}

// A plugin of ours behind a linked skills folder cannot be removed, and it runs
// the program, so the program stays.
func TestUninstallKeepsProgramForPluginBehindLink(t *testing.T) {
	s := newSandbox(t)
	oldList, oldLook := installer.ListPlugins, installer.LookPath
	t.Cleanup(func() { installer.ListPlugins, installer.LookPath = oldList, oldLook })
	installer.LookPath = func(string) (string, error) { return "claude", nil }
	installer.ListPlugins = func() ([]byte, error) { return []byte(`[{"id":"hypercompact@skills-dir"}]`), nil }
	for _, agent := range []string{"claude", "codex"} {
		if _, err := installer.Install(agent, "user", ".", "compact", s.exe); err != nil {
			t.Fatal(err)
		}
	}
	skills, dot := filepath.Join(s.home, ".claude", "skills"), filepath.Join(s.home, "dot")
	if err := os.Rename(skills, dot); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dot, skills); err != nil {
		t.Skip(err)
	}
	out, code, _ := uninstall("", "--yes")
	if code != 1 || !exists(s.exe) || !strings.Contains(out, filepath.Join(skills, "hypercompact")) {
		t.Fatalf("code=%d:\n%s", code, out)
	}
	if !exists(filepath.Join(dot, "hypercompact", ".claude-plugin", "plugin.json")) || exists(filepath.Join(s.home, ".codex", "hooks.json")) {
		t.Fatalf("followed the link, or left another client:\n%s", out)
	}
}
