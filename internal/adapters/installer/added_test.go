package installer

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// What the user adds to Antigravity's plugin files survives an install and an
// uninstall, and is named.
func TestAgyPluginFilesKeepWhatTheUserAdded(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		add        func(text string) string
	}{
		{"env in our server", "mcp_config.json", replace(`"type": "stdio"`, `"type": "stdio", "env": {"T": "keep"}`)},
		{"second server", "mcp_config.json", replace(`"mcpServers": {`, `"mcpServers": {"mine": {"command": "keep"},`)},
		{"key beside servers", "mcp_config.json", replace("{", `{"keep": 1,`)},
		{"comment", "mcp_config.json", replace("{", "{ // keep")},
		{"hook set", "hooks.json", replace("{", `{"keep": {"SessionStart": [{"type": "command", "command": "mine"}]},`)},
		{"event", "hooks.json", replace(`"hypercompact": {`, `"hypercompact": {"Stop": [{"type": "command", "command": "keep"}],`)},
		{"handler beside ours", "hooks.json", replace(`"SessionStart": [`, `"SessionStart": [{"type": "command", "command": "keep"},`)},
		{"handler in our group", "hooks.json", replace(`"hooks": [`, `"hooks": [{"type": "command", "command": "keep"},`)},
		{"edited handler", "hooks.json", replace(`"timeout": 10`, `"timeout": 99`)},
		{"disabled", "hooks.json", replace(`"hypercompact": {`, `"hypercompact": {"enabled": "keep",`)},
		{"key in manifest", "plugin.json", replace("{", `{"keep": true,`)},
		{"edited manifest", "plugin.json", replace("Reversible", "keep")},
		{"null in manifest", "plugin.json", replace("{", `{"keep": null,`)},
	} {
		for _, scope := range []string{"user", "project"} {
			t.Run(tc.name+" "+scope, func(t *testing.T) {
				h := newHome(t)
				dir, err := configPath("agy", scope, h.home)
				if err != nil {
					t.Fatal(err)
				}
				run := func(mode, bin string) {
					t.Helper()
					if _, err := Install("agy", scope, h.home, mode, bin); err != nil {
						t.Fatal(err)
					}
				}
				run("compact", testBin)
				path := filepath.Join(dir, tc.file)
				added := tc.add(read(t, path))
				put(t, path, added)
				word := "keep"
				if tc.name == "edited handler" {
					word = "99"
				}
				named := func() {
					t.Helper()
					if !strings.Contains(strings.Join(Notes("agy", scope, h.home), "\n"), path) {
						t.Fatalf("%s is not named: %q", path, Notes("agy", scope, h.home))
					}
					if !strings.Contains(read(t, path), word) {
						t.Fatalf("lost:\n%s", read(t, path))
					}
				}
				run("compact", testBin)
				if read(t, path) != added {
					t.Fatalf("an install with nothing to do changed it:\n%s", read(t, path))
				}
				named()
				run("observe", "/opt/hypercomp")
				named()
				if _, err := Uninstall("agy", scope, h.home); err != nil {
					t.Fatal(err)
				}
				named()
				for _, f := range []string{"plugin.json", "hooks.json", "mcp_config.json"} {
					if f != tc.file && !missing(filepath.Join(dir, f)) {
						t.Fatalf("%s stayed:\n%s", f, read(t, filepath.Join(dir, f)))
					}
				}
				ours := "handle agy"
				if tc.name == "edited handler" || tc.file == "plugin.json" {
					ours = ""
				}
				if ours != "" && strings.Contains(read(t, path), ours) {
					t.Fatalf("our entry stayed:\n%s", read(t, path))
				}
			})
		}
	}
}

func replace(old, new string) func(string) string {
	return func(s string) string { return strings.Replace(s, old, new, 1) }
}

// What a release wrote is still refreshed and removed, whoever re-indented it.
func TestAgyPluginFilesOfOursGo(t *testing.T) {
	for _, reindent := range []bool{false, true} {
		h := newHome(t)
		install(t, "agy")
		dir, _ := configPath("agy", "user", ".")
		for _, f := range []string{"plugin.json", "hooks.json", "mcp_config.json"} {
			if reindent {
				path := filepath.Join(dir, f)
				put(t, path, strings.ReplaceAll(read(t, path), "  ", "\t"))
			}
		}
		if _, err := Install("agy", "user", ".", "observe", "/opt/hypercomp"); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{"hooks.json", "mcp_config.json"} {
			got := read(t, filepath.Join(dir, f))
			if strings.Contains(got, testBin) || !strings.Contains(got, "/opt/hypercomp") {
				t.Fatalf("not refreshed:\n%s", got)
			}
		}
		if len(Notes("agy", "user", ".")) > 0 {
			t.Fatal(Notes("agy", "user", "."))
		}
		uninstall(t, "agy")
		if !missing(dir) {
			t.Fatalf("the folder stayed, under %s", h.home)
		}
	}
}

func TestStaleRecordDoesNotTakeAnotherProgramsEntry(t *testing.T) {
	h := newHome(t)
	path := filepath.Join(h.codex, "config.toml")
	install(t, "codex")
	mine := "[mcp_servers.hypercompact-skills]\ncommand = \"/opt/mine/hypercomp\"\nargs = [\"skills\", \"mcp\"]\n\n[mcp_servers.hypercompact-skills.env]\nA = \"b\"\n"
	put(t, path, mine)
	install(t, "codex")
	uninstall(t, "codex")
	if read(t, path) != mine {
		t.Fatalf("changed:\n%s", read(t, path))
	}
}

// Skills folders that hold no plugin do not stop anything.
func TestSkillsFolderThatHoldsNothing(t *testing.T) {
	for _, kind := range []string{"link to itself", "file", "plugin folder linked to itself", "plugin folder dangling"} {
		t.Run(kind, func(t *testing.T) {
			h := newHome(t)
			listsPlugin(t)
			path := filepath.Join(h.claude, "skills")
			if strings.HasPrefix(kind, "plugin") {
				path = filepath.Join(path, "hypercompact")
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "file":
				put(t, path, "mine")
			case "plugin folder dangling":
				if err := os.Symlink(filepath.Join(h.home, "gone"), path); err != nil {
					t.Skip(err)
				}
			default:
				if err := os.Symlink(path, path); err != nil {
					t.Skip(err)
				}
			}
			install(t, "claude")
			if _, err := InstallSkill("claude", "user", "."); err != nil {
				t.Fatal(err)
			}
			if !holdsOurs(filepath.Join(h.claude, "settings.json"), "handle claude") {
				t.Fatal("no insertion")
			}
			uninstall(t, "claude")
			if err := UninstallSkill("claude", "user", "."); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(path); err != nil || !missing(filepath.Join(h.home, "gone")) {
				t.Fatal("folder touched")
			}
		})
	}
}

func TestUnreadableSkillsFolderIsSaid(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits do not block reading")
	}
	h := newHome(t)
	listsPlugin(t)
	dir := filepath.Join(h.claude, "skills")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	_, install := Install("claude", "user", ".", "compact", testBin)
	_, uninstall := Uninstall("claude", "user", ".")
	for _, err := range []error{install, uninstall, UninstallSkill("claude", "user", ".")} {
		if err == nil || !strings.Contains(err.Error(), dir+" cannot be read (permission denied)") || strings.Contains(err.Error(), "stat ") {
			t.Fatal(err)
		}
	}
}

// What quotes a program path and what recognises it have to agree.
func TestQuotedProgramPathsAreRecognised(t *testing.T) {
	for _, bin := range []string{"/home/o'brien/bin/hypercomp", "/home/'a' b/hypercomp", "/home/a'/'b/hypercomp", `/home/a"b & c/hypercomp`} {
		for _, form := range []string{"folder", "settings"} {
			t.Run(bin+" "+form, func(t *testing.T) {
				h := newHome(t)
				Executable = func() (string, error) { return bin, nil }
				if form == "folder" {
					listsPlugin(t)
				}
				for _, mode := range []string{"compact", "observe"} {
					for _, agent := range []string{"claude", "codex", "agy"} {
						if _, err := Install(agent, "user", ".", mode, bin); err != nil {
							t.Fatalf("install %s (%s): %v", agent, mode, err)
						}
						if notes := Notes(agent, "user", "."); len(notes) > 0 {
							t.Fatalf("%s: %q", agent, notes)
						}
					}
				}
				if text := treeText(t, h.home); strings.Contains(text, "--mode compact") {
					t.Fatalf("the old mode stayed:\n%s", text)
				}
				uninstall(t, "claude", "codex", "agy")
				if text := treeText(t, h.home); strings.Contains(text, " handle ") {
					t.Fatalf("hooks stayed:\n%s", text)
				}
			})
		}
	}
}

func TestNullIsNotTakenForAnObject(t *testing.T) {
	for file, texts := range map[string][]string{
		"mcp_config.json": {"null"},
		"hooks.json":      {"null", `{"hypercompact": null, "a": 1}`, `{"hypercompact": {"SessionStart": null}, "a": 1}`},
		"plugin.json":     {"null"},
	} {
		for _, text := range texts {
			t.Run(file+" "+text, func(t *testing.T) {
				h := newHome(t)
				dir, err := configPath("agy", "user", h.home)
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(dir, file)
				put(t, path, text)
				_, err = Install("agy", "user", ".", "compact", testBin)
				if err == nil || !strings.Contains(err.Error(), "JSON") || strings.Contains(err.Error(), "literal") {
					t.Fatalf("got %v", err)
				}
				if read(t, path) != text {
					t.Fatalf("changed:\n%s", read(t, path))
				}
			})
		}
	}
}
