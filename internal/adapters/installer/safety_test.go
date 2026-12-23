package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestCodexNeverWritesOrDamagesOtherSpellings(t *testing.T) {
	for name, text := range map[string]string{
		"inline servers":       "mcp_servers = { other = { command = \"x\" } }\n",
		"inline ours":          "mcp_servers = { hypercompact-skills = { command = \"mine\" } }\n",
		"quoted header":        "[mcp_servers.\"hypercompact-skills\"]\ncommand = \"mine\"\n",
		"spaced header":        "[ mcp_servers.hypercompact-skills ]\ncommand = \"mine\"\n",
		"dotted key":           "[mcp_servers]\nhypercompact-skills.command = \"mine\"\n",
		"quoted release":       "[mcp_servers.\"hypercompact-skills\"]\ncommand = \"/old/hypercomp\"\nargs = [\"skills\", \"mcp\"]\n",
		"broken":               "a = \n",
		"duplicate":            "a = 1\na = 2\n",
		"servers is a number":  "mcp_servers = 1\n",
		"own table, other has": "[mcp_servers.hypercompact-skills]\ncommand = \"mine\"\n[mcp_servers.hypercoop]\ncommand = \"hypercoop\"\nargs = [\"skills\", \"mcp\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			path := filepath.Join(h.codex, "config.toml")
			put(t, path, text)
			_, err := Install("codex", "user", ".", "compact", testBin)
			after := read(t, path)
			if err == nil {
				// Without an error the file must be valid and keep what was there.
				var m map[string]any
				if _, perr := toml.Decode(after, &m); perr != nil || !strings.HasPrefix(after, text) {
					t.Fatalf("damaged: %v %q", perr, after)
				}
			} else if after != text || !strings.Contains(err.Error(), path) {
				t.Fatalf("err=%v file=%q", err, after)
			}
			if _, err := Uninstall("codex", "user", "."); err != nil && !strings.Contains(err.Error(), path) {
				t.Fatal(err)
			}
			if got := read(t, path); got != text {
				t.Fatalf("after uninstall: %q", got)
			}
		})
	}
}

func TestCodexKeepsAndNamesTablesThatAreNotFromARelease(t *testing.T) {
	for name, table := range map[string]string{
		"own":    "[mcp_servers.hypercompact-skills]\ncommand = \"mine\"\n\n[mcp_servers.hypercoop]\ncommand = \"hypercoop\"\nargs = [\"skills\", \"mcp\"]\n",
		"edited": "[mcp_servers.hypercompact-skills]\ncommand = \"/old/hypercomp\"\nargs = [\"skills\", \"mcp\"]\nstartup_timeout_sec = 30\n",
		"args":   "# BEGIN hypercompact-skills MCP\n[mcp_servers.hypercompact-skills]\ncommand = \"/old/hypercomp\"\nargs = [\"skills\", \"mcp\", \"-v\"]\n# END hypercompact-skills MCP\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			path := filepath.Join(h.codex, "config.toml")
			put(t, path, table)
			install(t, "codex")
			if got := read(t, path); got != table {
				t.Fatalf("install: %q", got)
			}
			if notes := strings.Join(Notes("codex", "user", "."), "\n"); !strings.Contains(notes, path) {
				t.Fatalf("not named: %q", notes)
			}
			uninstall(t, "codex")
			if got := read(t, path); got != table {
				t.Fatalf("uninstall: %q", got)
			}
		})
	}
	h := newHome(t)
	path := filepath.Join(h.codex, "config.toml")
	put(t, path, "[mcp_servers.hypercompact-skills]\ncommand = \"/old/hypercomp\"\nargs = [\"skills\", \"mcp\"]\n")
	install(t, "codex")
	if got := read(t, path); !strings.Contains(got, testBin) || strings.Contains(got, "/old/") {
		t.Fatalf("release table not updated: %q", got)
	}
}

// works reports whether one form of the Claude setup is complete.
func works(t *testing.T, h homes) string {
	t.Helper()
	dir := pluginDir(h)
	whole := func(path, want string) bool {
		b, err := os.ReadFile(path)
		return err == nil && strings.Contains(string(b), want)
	}
	switch {
	case whole(filepath.Join(dir, ".claude-plugin", "plugin.json"), "hypercompact") &&
		whole(filepath.Join(dir, "hooks", "hooks.json"), "handle claude") && whole(filepath.Join(dir, ".mcp.json"), skillsMCPName):
		return "folder"
	case whole(filepath.Join(h.claude, "settings.json"), "handle claude") && whole(filepath.Join(h.home, ".claude.json"), skillsMCPName):
		return "settings"
	}
	return "none"
}

func TestFailedInstallKeepsTheWorkingForm(t *testing.T) {
	for name, c := range map[string]struct {
		folder     bool // the form installed first
		list       string
		inSettings bool
		file, text string
	}{
		"broken settings, --in-settings": {true, listed, true, ".claude/settings.json", "{"},
		"broken settings, not listed":    {true, "[]", false, ".claude/settings.json", "{"},
		"broken settings naming us":      {true, listed, false, ".claude/settings.json", "{ handle claude"},
		"old form, broken .claude.json":  {false, listed, false, ".claude.json", "{ hypercompact-skills"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			if c.folder {
				listing(t, listed, nil)
			}
			install(t, "claude")
			was := works(t, h)
			put(t, filepath.Join(h.home, filepath.FromSlash(c.file)), c.text)
			settings, _ := os.ReadFile(filepath.Join(h.claude, "settings.json"))
			listing(t, c.list, nil)
			if _, err := Install("claude", "user", ".", "compact", testBin, c.inSettings); err == nil {
				t.Fatal("expected an error")
			}
			now, _ := os.ReadFile(filepath.Join(h.claude, "settings.json"))
			if string(now) != string(settings) || read(t, filepath.Join(h.home, filepath.FromSlash(c.file))) != c.text {
				t.Fatalf("shared files changed: %q", now)
			}
			if c.folder && works(t, h) != "folder" || !c.folder && (was != "settings" || !missing(pluginDir(h))) {
				t.Fatalf("was %s, now %s", was, works(t, h))
			}
		})
	}
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files[path] = read(t, path)
		}
		return nil
	})
	return files
}

func TestEveryFailedStepOfAMoveIsUndone(t *testing.T) {
	for name, c := range map[string]struct{ from, to bool }{ // true: the folder
		"to folder": {false, true}, "to settings": {true, false}, "folder again": {true, true},
	} {
		t.Run(name, func(t *testing.T) {
			for n := 1; ; n++ {
				h := newHome(t)
				put(t, filepath.Join(h.claude, "settings.json"), "{\n  \"a\": 1\n}\n")
				listing(t, listed, nil)
				if _, err := Install("claude", "user", ".", "compact", testBin, !c.from); err != nil {
					t.Fatal(err)
				}
				before := snapshot(t, h.home)
				steps := 0
				realRename, realRemove := rename, removePath
				failing := func() error {
					if steps++; steps == n {
						return errors.New("disk full")
					}
					return nil
				}
				rename = func(a, b string) error {
					if err := failing(); err != nil {
						return err
					}
					return realRename(a, b)
				}
				removePath = func(p string) error {
					if _, err := os.Lstat(p); err == nil {
						if info, _ := os.Lstat(p); !info.IsDir() {
							if err := failing(); err != nil {
								return err
							}
						}
					}
					return realRemove(p)
				}
				_, err := Install("claude", "user", ".", "observe", testBin, !c.to)
				rename, removePath = realRename, realRemove
				if steps < n {
					if n < 3 {
						t.Fatalf("only %d steps", steps)
					}
					return
				}
				if err == nil {
					continue // a step whose failure does not matter
				}
				after := snapshot(t, h.home)
				for path, text := range before {
					if after[path] != text {
						t.Fatalf("step %d: %s was %q, is %q (%v)", n, path, text, after[path], err)
					}
				}
				for path := range after {
					if _, ok := before[path]; !ok {
						t.Fatalf("step %d: %s was left behind (%v)", n, path, err)
					}
				}
			}
		})
	}
}

func TestCommentsInOurEntriesSurviveUninstall(t *testing.T) {
	for what, at := range map[string]string{
		"in a group":    "\"hooks\": [\n",
		"in a handler":  "\"command\":",
		"before events": "\"hooks\": {\n",
		"in an event":   "\"PreCompact\": [\n",
	} {
		t.Run(what, func(t *testing.T) {
			h := newHome(t)
			path := filepath.Join(h.claude, "settings.json")
			put(t, path, "{\n  \"a\": 1\n}\n")
			install(t, "claude")
			text := read(t, path)
			i := strings.Index(text, at)
			if what == "in a group" {
				i = strings.Index(text, "\"SessionStart\"")
				i += strings.Index(text[i:], at)
			}
			if what == "in a handler" {
				text = text[:i] + "// mine\n            " + text[i:]
			} else {
				text = text[:i+len(at)] + "// mine\n" + text[i+len(at):]
			}
			put(t, path, text)
			uninstall(t, "claude")
			got := read(t, path)
			if _, err := decodeJSON([]byte(got)); err != nil || !strings.Contains(got, "// mine") || strings.Contains(got, "handle claude") {
				t.Fatalf("%v: %q", err, got)
			}
		})
	}
}

func TestReadOnlyFolderNamesTheTarget(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX folder permissions")
	}
	h := newHome(t)
	path := filepath.Join(h.codex, "hooks.json")
	put(t, path, "{}\n")
	if err := os.Chmod(h.codex, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(h.codex, 0o700) })
	if _, err := Install("codex", "user", ".", "compact", testBin); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("err=%v", err)
	}
}

func TestUndoStopsAtAFileSomeoneElseChanged(t *testing.T) {
	h := newHome(t)
	listing(t, listed, nil)
	for _, path := range []string{filepath.Join(h.claude, "settings.json"), filepath.Join(h.home, ".claude.json")} {
		put(t, path, "{\"a\": 1}\n")
	}
	if _, err := Install("claude", "user", ".", "compact", testBin, true); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(h.claude, "settings.json")
	real := rename
	t.Cleanup(func() { rename = real })
	rename = func(a, b string) error {
		if filepath.Base(b) == ".claude.json" {
			put(t, settings, "{\"theirs\": 1}\n")
			return errors.New("disk full")
		}
		return real(a, b)
	}
	_, err := Install("claude", "user", ".", "compact", testBin)
	if err == nil || !strings.Contains(err.Error(), "changed by another program") {
		t.Fatal(err)
	}
	// The old entries are gone from the settings, so the folder has to stay.
	if got := works(t, h); got != "folder" {
		t.Fatalf("form left: %s", got)
	}
}

func TestCodexInlineServersInAnySpellingAreRefused(t *testing.T) {
	for name, text := range map[string]string{
		"escaped key":     "\"mcp\\u005fservers\" = { other = { command = \"x\" } }\n",
		"after an array":  "x = [\n[1],\n]\nmcp_servers = {}\n",
		"after a comment": "# [not a table]\n 'mcp_servers' = {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			path := filepath.Join(h.codex, "config.toml")
			put(t, path, text)
			if _, err := Install("codex", "user", ".", "compact", testBin); err == nil || !strings.Contains(err.Error(), path) || read(t, path) != text {
				t.Fatalf("err=%v file=%q", err, read(t, path))
			}
		})
	}
}

func TestCodexKeysInOurTableAreEdits(t *testing.T) {
	const head = "[mcp_servers.hypercompact-skills]\ncommand = \"/old/hypercomp\"\nargs = [\"skills\", \"mcp\"]\n"
	for name, table := range map[string]string{
		"inline table": head + "env = { TOKEN = \"v\" }\n",
		"dotted key":   head + "env.TOKEN = \"v\"\n",
		"after a BOM":  "\ufeff" + head + "enabled = false\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			path := filepath.Join(h.codex, "config.toml")
			put(t, path, table)
			install(t, "codex")
			uninstall(t, "codex")
			if got := read(t, path); got != table {
				t.Fatalf("%q", got)
			}
		})
	}
	// A release table is still ours after a byte order mark.
	h := newHome(t)
	path := filepath.Join(h.codex, "config.toml")
	put(t, path, "\ufeff"+head)
	install(t, "codex")
	uninstall(t, "codex")
	if got := read(t, path); strings.Contains(got, skillsMCPName) {
		t.Fatalf("%q", got)
	}
}

func TestCodexByteOrderMarkSurvivesARoundTrip(t *testing.T) {
	for _, text := range []string{"", "\n", "# c\n", "a = 1\n", "[t]\nb = 2\n", "a = 1\n\n\n[t]\nb = 2"} {
		for _, eol := range []string{"\n", "\r\n"} {
			h := newHome(t)
			path := filepath.Join(h.codex, "config.toml")
			before := bom + strings.ReplaceAll(text, "\n", eol)
			put(t, path, before)
			install(t, "codex")
			uninstall(t, "codex")
			if got := read(t, path); got != before {
				t.Errorf("%q came back as %q", before, got)
			}
		}
	}
	// The user deletes everything before our table; the mark stays.
	for _, before := range []string{bom + "a = 1\n", bom, ""} {
		h := newHome(t)
		path := filepath.Join(h.codex, "config.toml")
		if before != "" {
			put(t, path, before)
		}
		install(t, "codex")
		text := read(t, path)
		put(t, path, bom+text[strings.Index(text, codexMCPBeginTag):])
		uninstall(t, "codex")
		if before == "" {
			// We created the file and nothing else is in it.
			if !missing(path) {
				t.Errorf("created file left: %q", read(t, path))
			}
		} else if got := read(t, path); got != bom {
			t.Errorf("%q came back as %q", before, got)
		}
	}
}

// What the user had under our name before setup is kept and named.
func TestEntriesUnderOurNameAreNotLost(t *testing.T) {
	toml, js := filepath.Join(".codex", "config.toml"), `{"mcpServers": {"hypercompact-skills": {"env": {"A": "1"}}}}`+"\n"
	for name, c := range map[string]struct{ agent, file, text string }{
		"subtable":        {"codex", toml, "[mcp_servers.hypercompact-skills.env]\nA = \"1\"\n"},
		"dotted":          {"codex", toml, "mcp_servers.hypercompact-skills.env.A = \"1\"\n"},
		"inline":          {"codex", toml, "mcp_servers.hypercompact-skills = { env = { A = \"1\" } }\n"},
		"array of tables": {"codex", toml, "[[mcp_servers.hypercompact-skills]]\nA = \"1\"\n"},
		"nested array":    {"codex", toml, "[[mcp_servers.hypercompact-skills.x]]\nA = \"1\"\n"},
		"claude":          {"claude", ".claude.json", js},
		"gemini":          {"agy", filepath.Join(".gemini", "settings.json"), js},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			path := filepath.Join(h.home, c.file)
			put(t, path, c.text)
			install(t, c.agent)
			if got := read(t, path); got != c.text {
				t.Fatalf("install: %q", got)
			}
			if c.agent != "agy" && !strings.Contains(strings.Join(Notes(c.agent, "user", "."), "\n"), path) {
				t.Fatalf("not named: %v", Notes(c.agent, "user", "."))
			}
			uninstall(t, c.agent)
			if got := read(t, path); got != c.text {
				t.Fatalf("uninstall: %q", got)
			}
		})
	}
}

// A URL is not a comment, also when the closing brace shares its line.
func TestURLsAndBracesOnOneLineSurviveARoundTrip(t *testing.T) {
	for _, text := range []string{
		"{\"u\": \"http://x/#a\"}\n",
		"{\n  \"u\": \"http://x/#a\"}\n",
		"{\n  \"u\": \"/* http://x\"}",
		"{\r\n  \"env\": {\r\n    \"U\": \"https://x//y\"}}\r\n",
		"{\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\"matcher\": \"Read\", \"hooks\": [{\"type\": \"command\", \"command\": \"curl http://x\"}]}]}}\n",
		"{\n  \"mcpServers\": {\n    \"other\": {\"url\": \"http://x\"}}}\n",
	} {
		h := newHome(t)
		files := []string{filepath.Join(h.claude, "settings.json"), filepath.Join(h.home, ".claude.json"),
			filepath.Join(h.codex, "hooks.json"), filepath.Join(h.home, ".gemini", "settings.json")}
		for _, path := range files {
			put(t, path, text)
		}
		install(t, "claude", "codex", "agy")
		uninstall(t, "claude", "codex", "agy")
		for _, path := range files {
			if got := read(t, path); got != text {
				t.Errorf("%s: %q came back as %q", path, text, got)
			}
		}
	}
}

func TestEntryStartsAProgramHoweverItIsQuoted(t *testing.T) {
	const program = "/opt/my tools/hypercomp"
	for command, want := range map[string]bool{
		program:                                  true,
		"'" + program + "' handle claude":        true,
		`"` + program + `" handle claude`:        true,
		"& '" + program + "' handle claude":      true,
		program + "-wrapper handle claude":       false,
		"env X=1 '" + program + "' handle codex": false,
		"/opt/wrapper '" + program + "'":         false,
	} {
		if got := (Entry{commands: []string{command}}).Starts(program); got != want {
			t.Errorf("%q: %v", command, got)
		}
	}
}

// Only the program tells our server from one of the user's own.
func TestOnlyOurProgramMakesAServerOurs(t *testing.T) {
	ours := []string{testBin, "/home/a b/.local/bin/hypercomp", `C:\Users\A B\bin\hypercomp.exe`, "C:/bin/hypercomp.EXE", "hypercomp", "/x/hc-hooks"}
	foreign := []string{"/opt/company/audit-proxy", "/opt/wrapper", "/usr/bin/hypercomp-wrapper", "/x/myhypercomp", "/opt/hypercomp/proxy", "hypercomp skills"}
	forms := []struct {
		name, agent, file, text string
		inSettings              bool
	}{
		{"codex", "codex", ".codex/config.toml", "[mcp_servers.hypercompact-skills]\ncommand = %s\nargs = [\"skills\", \"mcp\"]\n", false},
		{"claude settings", "claude", ".claude.json", "{\n  \"mcpServers\": {\n    \"hypercompact-skills\": {\"command\": %s, \"args\": [\"skills\", \"mcp\"]}\n  }\n}\n", true},
		{"claude folder", "claude", ".claude.json", "{\n  \"mcpServers\": {\n    \"hypercompact-skills\": {\"type\": \"stdio\", \"command\": %s, \"args\": [\"skills\", \"mcp\"]}\n  }\n}\n", false},
		{"gemini", "agy", ".gemini/settings.json", "{\n  \"mcpServers\": {\"hypercompact-skills\": {\"command\": %s, \"args\": [\"skills\", \"mcp\"]}}\n}\n", false},
	}
	for _, f := range forms {
		for _, command := range append(append([]string{}, ours...), foreign...) {
			t.Run(f.name+" "+command, func(t *testing.T) {
				h := newHome(t)
				if f.name == "claude folder" {
					listing(t, listed, nil)
				}
				path := filepath.Join(h.home, filepath.FromSlash(f.file))
				quoted, _ := json.Marshal(command)
				text := fmt.Sprintf(f.text, quoted)
				put(t, path, text)
				own := slices.Contains(ours, command)
				if _, err := Install(f.agent, "user", ".", "compact", testBin, f.inSettings); err != nil {
					t.Fatal(err)
				}
				named := strings.Contains(strings.Join(Notes(f.agent, "user", "."), "\n"), path)
				if !own {
					if got := read(t, path); got != text || !named || f.agent == "claude" && !missing(pluginDir(h)) {
						t.Fatalf("install: named=%v %q", named, got)
					}
					if f.agent == "codex" && isMCPInstalled(f.agent, "user", ".") || f.agent == "claude" && isMCPInstalled(f.agent, "user", ".") {
						t.Fatal("status counts a server that is not ours")
					}
				} else if named {
					t.Fatalf("taken for an edit: %v", Notes(f.agent, "user", "."))
				}
				uninstall(t, f.agent)
				got, _ := os.ReadFile(path)
				if !own && string(got) != text || own && strings.Contains(string(got), skillsMCPName) {
					t.Fatalf("uninstall: %q", got)
				}
			})
		}
		// The user points our own entry somewhere else after installing.
		if f.name == "claude folder" {
			continue // the folder form leaves no entry to change
		}
		t.Run(f.name+" changed later", func(t *testing.T) {
			h := newHome(t)
			path := filepath.Join(h.home, filepath.FromSlash(f.file))
			put(t, path, fmt.Sprintf(f.text, `"/old/hypercomp"`))
			install(t, f.agent)
			text := strings.ReplaceAll(read(t, path), testBin, "/opt/wrapper")
			text = strings.ReplaceAll(text, "/old/hypercomp", "/opt/wrapper")
			put(t, path, text)
			install(t, f.agent)
			uninstall(t, f.agent)
			if got := read(t, path); !strings.Contains(got, "/opt/wrapper") {
				t.Fatalf("%q", got)
			}
		})
	}
}
