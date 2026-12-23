package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hypercompact/skills"
)

// Entries from before an install are the user's when they hold more than a
// release writes.
func TestEntryFromBeforeTheInstall(t *testing.T) {
	head := "[mcp_servers.hypercompact-skills]\ncommand = \"" + testBin + "\"\nargs = [\"skills\", \"mcp\"]\n"
	env := "\n[mcp_servers.hypercompact-skills.env]\nMY_TOKEN = \"keep-me\"\n"
	tools := "\n[mcp_servers.hypercompact-skills.tools.skill_open]\napproval_mode = \"approve\"\n"
	inline := "[mcp_servers]\nhypercompact-skills = { command = \"" + testBin + "\", args = [\"skills\", \"mcp\"]"
	server := `"command": "` + testBin + `", "args": ["skills", "mcp"]`
	for _, tc := range []struct {
		name, agent, rel, before string
		users                    bool
	}{
		{"codex env subtable", "codex", ".codex/config.toml", head + env, true},
		{"codex env first", "codex", ".codex/config.toml", strings.TrimPrefix(env, "\n") + "\n" + head, true},
		{"codex env inline", "codex", ".codex/config.toml", head + "env = { A = \"b\" }\n", true},
		{"codex env and tools", "codex", ".codex/config.toml", head + tools + env, true},
		{"codex inline entry with env", "codex", ".codex/config.toml", inline + ", env = { A = \"b\" } }\n", true},
		{"codex inline entry", "codex", ".codex/config.toml", inline + " }\n", true},
		{"codex quoted header", "codex", ".codex/config.toml", strings.Replace(head, "hypercompact-skills]", "\"hypercompact-skills\"]", 1), true},
		{"codex marked with env", "codex", ".codex/config.toml", codexMCPBeginTag + "\n" + head + codexMCPEndTag + "\n" + env, true},
		{"codex as 1.2.0 wrote it", "codex", ".codex/config.toml", codexMCPBeginTag + "\n" + head + codexMCPEndTag + "\n", false},
		{"codex with approvals", "codex", ".codex/config.toml", head + tools, false},
		{"claude env", "claude", ".claude.json", `{"mcpServers": {"hypercompact-skills": {` + server + `, "env": {"T": "k"}}}}`, true},
		{"agy env", "agy", ".gemini/settings.json", `{"mcpServers": {"hypercompact-skills": {` + server + `, "env": {"T": "k"}}}}`, true},
		{"claude release", "claude", ".claude.json", `{"mcpServers": {"hypercompact-skills": {"type": "stdio", ` + server + `}}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHome(t)
			path := filepath.Join(h.home, tc.rel)
			put(t, path, tc.before)
			// Twice: the first round leaves no record, which must not read as ours.
			for range 2 {
				install(t, tc.agent)
				if got := read(t, path); tc.users && got != tc.before {
					t.Fatalf("install changed a user's entry:\n%s", got)
				}
				named := len(EditedEntries(tc.agent, "user", ".")) > 0
				if named != tc.users {
					t.Fatalf("named after install = %v", named)
				}
				uninstall(t, tc.agent)
				b, err := os.ReadFile(path)
				if tc.users {
					if string(b) != tc.before {
						t.Fatalf("uninstall changed a user's entry (%v):\n%s", err, b)
					}
					if len(EditedEntries(tc.agent, "user", ".")) == 0 {
						t.Fatal("uninstall does not name it")
					}
				} else if strings.Contains(string(b), "hypercompact-skills") {
					t.Fatalf("our own entry stayed:\n%s", b)
				}
				put(t, path, tc.before)
			}
		})
	}
}

// Subtables added after an install that wrote the entry go with it.
func TestSubtablesAddedAfterInstallGo(t *testing.T) {
	for _, before := range []string{"", "model = \"x\"\n"} {
		h := newHome(t)
		path := filepath.Join(h.codex, "config.toml")
		if before != "" {
			put(t, path, before)
		}
		install(t, "codex")
		text := read(t, path) + "\n[mcp_servers.hypercompact-skills.env]\nA = \"b\"\n"
		put(t, path, strings.Replace(strings.Replace(text, codexMCPBeginTag+"\n", "", 1), codexMCPEndTag+"\n", "", 1))
		install(t, "codex")
		if got := read(t, path); !strings.Contains(got, testBin) || len(EditedEntries("codex", "user", ".")) > 0 {
			t.Fatalf("treated as the user's:\n%s", got)
		}
		// Installing another program leaves it: it does not run that one.
		if _, err := Install("codex", "user", ".", "compact", "/opt/hypercomp"); err != nil {
			t.Fatal(err)
		}
		if got := read(t, path); !strings.Contains(got, testBin) {
			t.Fatalf("rewritten:\n%s", got)
		}
		uninstall(t, "codex")
		if b, _ := os.ReadFile(path); strings.Contains(string(b), "hypercompact-skills") {
			t.Fatalf("stayed:\n%s", b)
		}
	}
}

func listsPlugin(t *testing.T) {
	t.Helper()
	oldList, oldLook := ListPlugins, LookPath
	t.Cleanup(func() { ListPlugins, LookPath = oldList, oldLook })
	LookPath = func(string) (string, error) { return "claude", nil }
	ListPlugins = func() ([]byte, error) { return []byte(`[{"id":"hypercompact@skills-dir"}]`), nil }
}

// treeText is every file and folder under dir.
func treeText(t *testing.T, dir string) string {
	t.Helper()
	var all strings.Builder
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		b, _ := os.ReadFile(path)
		all.WriteString(path + "\x00" + string(b) + "\x00")
		return nil
	})
	return all.String()
}

func TestClosedSkillsFolder(t *testing.T) {
	link := func(t *testing.T, target, path string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Skip(err)
		}
	}
	readOnly := func(t *testing.T, dir string) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permission bits do not block writing")
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
	for _, tc := range []struct {
		name string
		make func(t *testing.T, h homes) (watched string)
	}{
		{"skills linked", func(t *testing.T, h homes) string {
			dot := filepath.Join(h.home, "dot")
			put(t, filepath.Join(dot, "other", "SKILL.md"), "mine")
			link(t, dot, filepath.Join(h.claude, "skills"))
			return dot
		}},
		{"skills linked relatively", func(t *testing.T, h homes) string {
			dot := filepath.Join(h.home, "dot")
			put(t, filepath.Join(dot, "x"), "")
			link(t, "../dot", filepath.Join(h.claude, "skills"))
			return dot
		}},
		{"skills dangling", func(t *testing.T, h homes) string {
			link(t, filepath.Join(h.home, "gone"), filepath.Join(h.claude, "skills"))
			return filepath.Join(h.home, "gone")
		}},
		{"claude dir linked", func(t *testing.T, h homes) string {
			dot := filepath.Join(h.home, "dot")
			put(t, filepath.Join(dot, "skills", "x"), "")
			link(t, dot, h.claude)
			return filepath.Join(dot, "skills")
		}},
		{"plugin folder linked", func(t *testing.T, h homes) string {
			dot := filepath.Join(h.home, "dot")
			put(t, filepath.Join(dot, "x"), "")
			link(t, dot, filepath.Join(h.claude, "skills", "hypercompact"))
			return dot
		}},
		{"skills read only", func(t *testing.T, h homes) string {
			dir := filepath.Join(h.claude, "skills")
			readOnly(t, dir)
			return dir
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHome(t)
			listsPlugin(t)
			watched := tc.make(t, h)
			before := treeText(t, watched)
			install(t, "claude")
			if p, err := InstallSkill("claude", "user", "."); err != nil || p != "" {
				t.Fatalf("skill = %q, %v", p, err)
			}
			install(t, "claude")
			settings := filepath.Join(h.claude, "settings.json")
			if !holdsOurs(settings, "handle claude") || !hasJSONMCP(filepath.Join(h.home, ".claude.json")) {
				t.Fatal("no insertion")
			}
			if InstallNote("claude", "user", false) == "" {
				t.Fatal("no reason given")
			}
			uninstall(t, "claude")
			if err := UninstallSkill("claude", "user", "."); err != nil {
				t.Fatal(err)
			}
			if got := treeText(t, watched); got != before {
				t.Fatalf("changed behind the link: %q", got)
			}
			if !missing(settings) || !missing(filepath.Join(h.home, ".claude.json")) {
				t.Fatal("settings entries stayed")
			}
		})
		if strings.Contains(tc.name, "dangling") {
			continue // nothing can be in it
		}
		t.Run(tc.name+" with a folder of that name", func(t *testing.T) {
			h := newHome(t)
			listsPlugin(t)
			var dir string
			switch {
			case strings.HasPrefix(tc.name, "plugin folder"):
				dir = filepath.Join(h.home, "dot")
			case strings.Contains(tc.name, "claude dir"):
				dir = filepath.Join(h.home, "dot", "skills", "hypercompact")
			case strings.Contains(tc.name, "linked"):
				dir = filepath.Join(h.home, "dot", "hypercompact")
			default:
				dir = filepath.Join(h.claude, "skills", "hypercompact")
			}
			if err := writeClaudePlugin(dir, "compact", testBin); err != nil {
				t.Fatal(err)
			}
			watched := tc.make(t, h)
			before := treeText(t, watched)
			// Current: kept, and nothing is added beside it.
			install(t, "claude")
			if !missing(filepath.Join(h.claude, "settings.json")) {
				t.Fatal("two registrations")
			}
			// Not current, not listed or asked for in the settings: nothing changes.
			fails := func(inSettings bool, mode string) {
				t.Helper()
				if _, err := Install("claude", "user", ".", mode, testBin, inSettings); err == nil {
					t.Fatal("installed")
				}
				if treeText(t, watched) != before || !missing(filepath.Join(h.claude, "settings.json")) {
					t.Fatal("changed")
				}
			}
			fails(false, "observe")
			if strings.Contains(tc.name, "linked") {
				fails(true, "compact")
				_, err := Uninstall("claude", "user", ".")
				if err == nil || !strings.Contains(err.Error(), filepath.Join(h.claude, "skills", "hypercompact")) {
					t.Fatalf("the folder left behind is not named: %v", err)
				}
				if treeText(t, watched) != before {
					t.Fatal("uninstall followed the link")
				}
			}
			ListPlugins = func() ([]byte, error) { return []byte("[]"), nil }
			if !strings.Contains(tc.name, "linked") || treeText(t, watched) == before {
				fails(false, "compact")
			}
		})
	}
}

func TestReadOnlyClaudeDirNamesTheFile(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits do not block writing")
	}
	h := newHome(t)
	listsPlugin(t)
	if err := os.MkdirAll(h.claude, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(h.claude, 0o755) })
	_, err := Install("claude", "user", ".", "compact", testBin)
	if err == nil || !strings.Contains(err.Error(), "settings.json") || !strings.Contains(err.Error(), "permission denied") {
		t.Fatal(err)
	}
	if !missing(filepath.Join(h.home, ".claude.json")) {
		t.Fatal("half installed")
	}
}

func TestUnreadableFolderIsNotCalledEdited(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits do not block reading")
	}
	h := newHome(t)
	listsPlugin(t)
	install(t, "claude")
	dir := filepath.Join(h.claude, "skills", "hypercompact", "hooks")
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	for _, run := range []func() (string, error){
		func() (string, error) { return Install("claude", "user", ".", "compact", testBin) },
		func() (string, error) { return Uninstall("claude", "user", ".") },
	} {
		if _, err := run(); err == nil || !strings.Contains(err.Error(), "permission denied") || strings.Contains(err.Error(), "edited") {
			t.Fatal(err)
		}
	}
}

// In a closed skills folder only a plugin counts.
func TestClosedSkillsFolderWithoutOurPlugin(t *testing.T) {
	for _, shape := range []string{"empty", "skill only", "own files", "a file", "another plugin"} {
		for _, readOnly := range []bool{false, true} {
			for _, inSettings := range []bool{false, true} {
				t.Run(fmt.Sprint(shape, readOnly, inSettings), func(t *testing.T) {
					if readOnly && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
						t.Skip("permission bits do not block writing")
					}
					h := newHome(t)
					listsPlugin(t)
					skillsDir := filepath.Join(h.claude, "skills")
					if !readOnly {
						skillsDir = filepath.Join(h.home, "dot")
						if err := os.MkdirAll(h.claude, 0o755); err != nil {
							t.Fatal(err)
						}
					}
					dir := filepath.Join(skillsDir, "hypercompact")
					switch shape {
					case "empty":
						if err := os.MkdirAll(dir, 0o755); err != nil {
							t.Fatal(err)
						}
					case "skill only":
						put(t, filepath.Join(dir, "SKILL.md"), string(skills.HypercompactSkillMD))
					case "own files":
						put(t, filepath.Join(dir, "hooks", "hooks.json"), "{}")
						put(t, filepath.Join(dir, ".mcp.json"), `{"mine": 1}`)
					case "a file":
						put(t, dir, "mine")
					default:
						put(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name": "mine"}`)
					}
					if readOnly {
						if err := os.Chmod(skillsDir, 0o555); err != nil {
							t.Fatal(err)
						}
						t.Cleanup(func() { _ = os.Chmod(skillsDir, 0o755) })
					} else if err := os.Symlink(skillsDir, filepath.Join(h.claude, "skills")); err != nil {
						t.Skip(err)
					}
					before := treeText(t, skillsDir)
					_, err := Install("claude", "user", ".", "compact", testBin, inSettings)
					if (err != nil) != (shape == "another plugin") {
						t.Fatal(err)
					}
					if err == nil && !holdsOurs(filepath.Join(h.claude, "settings.json"), "handle claude") {
						t.Fatal("no insertion")
					}
					if treeText(t, skillsDir) != before {
						t.Fatal("folder touched by install")
					}
					uninstall(t, "claude")
					if shape != "skill only" {
						if err := UninstallSkill("claude", "user", "."); err != nil {
							t.Fatal(err)
						}
					}
					if treeText(t, skillsDir) != before {
						t.Fatal("folder touched by uninstall")
					}
				})
			}
		}
	}
}

func TestUnreadableManifestIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits do not block reading")
	}
	h := newHome(t)
	listsPlugin(t)
	dir := filepath.Join(h.claude, "skills", "hypercompact", ".claude-plugin")
	put(t, filepath.Join(dir, "plugin.json"), "{}")
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(h.claude, "skills"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755); _ = os.Chmod(filepath.Join(h.claude, "skills"), 0o755) })
	for _, inSettings := range []bool{false, true} {
		if _, err := Install("claude", "user", ".", "compact", testBin, inSettings); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Fatal(err)
		}
	}
}
