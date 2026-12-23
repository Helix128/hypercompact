package installer

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"hypercompact/internal/adapters/hookenv"
)

const testBin = "/usr/local/bin/hypercomp"

type homes struct{ home, claude, codex, gemini string }

func newHome(t *testing.T) homes {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	self := Executable
	t.Cleanup(func() { Executable = self })
	Executable = func() (string, error) { return testBin, nil }
	return homes{home, filepath.Join(home, ".claude"), filepath.Join(home, ".codex"), filepath.Join(home, ".gemini")}
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func missing(path string) bool { _, err := os.Lstat(path); return os.IsNotExist(err) }

func copies(t *testing.T) []string {
	t.Helper()
	dir, err := hookenv.BackupDir()
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	return files
}

func install(t *testing.T, agents ...string) {
	t.Helper()
	for _, a := range agents {
		if _, err := Install(a, "user", ".", "compact", testBin); err != nil {
			t.Fatalf("install %s: %v", a, err)
		}
	}
}

func uninstall(t *testing.T, agents ...string) {
	t.Helper()
	for _, a := range agents {
		if _, err := Uninstall(a, "user", "."); err != nil {
			t.Fatalf("uninstall %s: %v", a, err)
		}
	}
}

var settingsShapes = map[string]string{
	"odd order":      "{\n  \"z\": 1,\n  \"a\": [3, 1],\n  \"m\": {\"y\": \"<&>\", \"b\": 12345678901234567890}\n}\n",
	"one line":       `{"b":1,"a":{"c":[1,2]}}`,
	"spaced line":    "{ \"b\": 1, \"a\": 2 }\n",
	"empty":          "{}",
	"empty newline":  "{}\n",
	"zero bytes":     "",
	"blank inside":   "{\n}\n",
	"comments":       "// head\n{\n  \"a\": 1 // why\n  /* tail */\n}\n// after\n",
	"only comment":   "{\n  // nothing yet\n}\n",
	"trailing comma": "{\n  \"a\": 1,\n}\n",
	"comma comment":  "{\n  \"a\": 1, // one\n}\n",
	"no newline":     "{\n  \"a\": 1\n}",
	"tabs":           "{\n\t\"a\": 1\n}\n",
	"bom":            "\ufeff{\n  \"a\": 1\n}\n",
	"empty hooks":    "{\n  \"hooks\": {},\n  \"mcpServers\": { }\n}\n",
	"empty event":    "{\n  \"hooks\": {\n    \"PreToolUse\": [\n    ]\n  }\n}\n",
	"user hooks":     "{\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\"matcher\": \"Bash\", \"hooks\": [{\"type\": \"command\", \"command\": \"echo mine\"}]}\n    ],\n    \"Stop\": [{\"hooks\": []}]\n  },\n  \"mcpServers\": {\"mine\": {\"command\": \"x\", \"args\": [\"a b\"]}}\n}\n",
	"user line":      `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"echo mine"}]}]},"mcpServers":{"mine":{"command":"x"}}}`,
}

func sharedFiles(h homes) []string {
	return []string{
		filepath.Join(h.claude, "settings.json"), filepath.Join(h.home, ".claude.json"),
		filepath.Join(h.codex, "hooks.json"), filepath.Join(h.gemini, "settings.json"),
	}
}

// roundTrip installs twice and uninstalls over text in every shared JSON file.
func roundTrip(t *testing.T, text string) {
	t.Helper()
	h := newHome(t)
	for _, f := range sharedFiles(h) {
		put(t, f, text)
	}
	agents := []string{"claude", "codex", "agy"}
	install(t, agents...)
	first := map[string]string{}
	for _, f := range sharedFiles(h) {
		first[f] = read(t, f)
		if _, err := decodeJSON([]byte(first[f])); err != nil {
			t.Fatalf("broken %s: %v\n%q", f, err, first[f])
		}
		if first[f] == text {
			t.Fatalf("nothing installed in %s", f)
		}
		if eol := lineEnding(text); strings.Contains(text, "\n") && lineEnding(first[f]) != eol {
			t.Fatalf("line endings of %s: %q", f, first[f])
		}
		if len(strings.TrimSpace(text)) > 3 && !strings.Contains(strings.TrimSpace(text), "\n") && strings.Contains(strings.TrimSpace(first[f]), "\n") {
			t.Fatalf("a one-line file grew lines: %q", first[f])
		}
	}
	install(t, agents...)
	for f, was := range first {
		if now := read(t, f); now != was {
			t.Fatalf("second install changed %s:\n%q\n%q", f, was, now)
		}
	}
	uninstall(t, agents...)
	for _, f := range sharedFiles(h) {
		if now := read(t, f); now != text {
			t.Fatalf("%s:\nwant %q\ngot  %q\ninstalled %q", f, text, now, first[f])
		}
	}
	if left := copies(t); len(left) != 0 {
		t.Fatalf("copies left after a clean removal: %v", left)
	}
}

func TestSharedFilesComeBackByteForByte(t *testing.T) {
	for name, text := range settingsShapes {
		for eol, end := range map[string]string{"lf": "\n", "crlf": "\r\n"} {
			t.Run(name+" "+eol, func(t *testing.T) { roundTrip(t, strings.ReplaceAll(text, "\n", end)) })
		}
	}
}

// randomSettings writes a settings file in a random style.
func randomSettings(seed int64) string {
	r := rand.New(rand.NewSource(seed))
	eol := []string{"\n", "\r\n"}[r.Intn(2)]
	unit := []string{"  ", "\t", "    "}[r.Intn(3)]
	oneLine := r.Intn(4) == 0
	comments, trailing := !oneLine && r.Intn(2) == 0, r.Intn(4) == 0
	var object func(depth int, names []string) string
	value := func(depth int) string {
		switch r.Intn(5) {
		case 0:
			return "[1, 2]"
		case 1:
			return `"a // b, } \" /*"`
		case 2:
			if depth < 3 {
				return object(depth+1, []string{"c", "d", "e"})
			}
			fallthrough
		default:
			return fmt.Sprint(r.Intn(100))
		}
	}
	object = func(depth int, names []string) string {
		var members []string
		for _, i := range r.Perm(len(names))[:r.Intn(len(names)+1)] {
			v := ""
			switch names[i] {
			case "hooks":
				v = []string{`{}`, `{"Stop": [{"hooks": [{"command": "echo"}]}]}`, `{"PreToolUse": []}`,
					`{"PostToolUse": [{"matcher": "Bash", "hooks": [{"command": "echo"}]}], "SessionStart": []}`}[r.Intn(4)]
			case "mcpServers":
				v = []string{`{}`, `{"mine": {"command": "x"}}`}[r.Intn(2)]
			default:
				v = value(depth)
			}
			members = append(members, fmt.Sprintf("%q:%s%s", names[i], []string{"", " "}[r.Intn(2)], v))
		}
		if len(members) == 0 {
			return []string{"{}", "{ }"}[r.Intn(2)]
		}
		var b strings.Builder
		b.WriteString("{")
		for i, m := range members {
			if !oneLine {
				b.WriteString(eol + strings.Repeat(unit, depth+1))
				if comments && r.Intn(3) == 0 {
					b.WriteString("// note" + eol + strings.Repeat(unit, depth+1))
				}
			}
			b.WriteString(m)
			if i < len(members)-1 || trailing {
				b.WriteString(",")
			}
			if comments && r.Intn(3) == 0 {
				b.WriteString([]string{" // why", " /* why */"}[r.Intn(2)])
			}
		}
		if !oneLine {
			b.WriteString(eol + strings.Repeat(unit, depth))
		}
		b.WriteString("}")
		return b.String()
	}
	text := object(0, []string{"hooks", "mcpServers", "theme", "env", "permissions"})
	if r.Intn(2) == 0 {
		text += eol
	}
	return text
}

func FuzzInsertionRoundTrip(f *testing.F) {
	for seed := range int64(100) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, seed int64) { roundTrip(t, randomSettings(seed)) })
}

func TestLaterChangesSurviveUninstall(t *testing.T) {
	h := newHome(t)
	settings := filepath.Join(h.claude, "settings.json")
	put(t, settings, "{\n  \"theme\": \"dark\",\n  \"gone\": true\n}\n")
	install(t, "claude")
	// The client rewrites a value, drops a key and appends its own hook and key.
	text := strings.Replace(read(t, settings), "\"dark\",\n  \"gone\": true", `"light"`, 1)
	text = strings.Replace(text, "\"PreToolUse\": [\n", "\"PreToolUse\": [\n      {\"hooks\": [{\"command\": \"echo later\"}]},\n", 1)
	text = strings.Replace(text, "\n  }\n}\n", "\n  },\n  \"model\": \"x\"\n}\n", 1)
	put(t, settings, text)
	uninstall(t, "claude")
	want := "{\n  \"theme\": \"light\",\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\"hooks\": [{\"command\": \"echo later\"}]}\n    ]\n  },\n  \"model\": \"x\"\n}\n"
	if got := read(t, settings); got != want {
		t.Fatalf("got %q\nfrom %q", got, text)
	}
}

func TestCreatedFilesGoWhenNothingElseIsInThem(t *testing.T) {
	h := newHome(t)
	install(t, "claude", "codex")
	uninstall(t, "claude", "codex")
	for _, f := range append(sharedFiles(h)[:3], filepath.Join(h.codex, "config.toml")) {
		if !missing(f) {
			t.Errorf("created file stays: %s %q", f, read(t, f))
		}
	}
	if left := copies(t); len(left) != 0 {
		t.Errorf("records left: %v", left)
	}
	install(t, "codex")
	hooks := filepath.Join(h.codex, "hooks.json")
	put(t, hooks, strings.Replace(read(t, hooks), "{\n", "{\n  \"mine\": 1,\n", 1))
	uninstall(t, "codex")
	if got := read(t, hooks); got != "{\n  \"mine\": 1\n}\n" {
		t.Errorf("created file with user content: %q", got)
	}
}

func TestUnusableFilesAreLeftAlone(t *testing.T) {
	h := newHome(t)
	settings := filepath.Join(h.claude, "settings.json")
	for _, text := range []string{`{"a":`, `[1]`, `{"hooks": []}`, `{"hooks": {"PreToolUse": 1}}`, `{"a" 1}`, `{,}`, `{"a":1,,}`, "{} /*"} {
		put(t, settings, text)
		_, err := Install("claude", "user", ".", "compact", testBin)
		if err == nil || !strings.Contains(err.Error(), settings) || read(t, settings) != text {
			t.Errorf("%q: err=%v file=%q", text, err, read(t, settings))
		}
	}
}

func TestEditRefusesForeignChanges(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	put(t, p, `{"a":1}`)
	err := insertJSON(p, noHooks, "", func([]byte, *node, map[string]any) ([]byte, error) { return []byte(`{"a":2}`), nil })
	if err == nil || !strings.Contains(err.Error(), p) || read(t, p) != `{"a":1}` {
		t.Fatalf("err=%v file=%q", err, read(t, p))
	}
}

func TestPrivateCopyIsKeptOnceAndNamedOnFailure(t *testing.T) {
	h := newHome(t)
	settings := filepath.Join(h.claude, "settings.json")
	put(t, settings, `{"a":1}`)
	install(t, "claude")
	if _, err := Install("claude", "user", ".", "observe", testBin); err != nil {
		t.Fatal(err)
	}
	var kept string
	for _, f := range copies(t) {
		if strings.HasSuffix(f, "-settings.json") {
			kept = f
		}
	}
	if kept == "" || read(t, kept) != `{"a":1}` {
		t.Fatalf("copy: %v", copies(t))
	}
	if info, _ := os.Stat(kept); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	put(t, settings, "{")
	_, err := Uninstall("claude", "user", ".")
	if err == nil || !strings.Contains(err.Error(), kept) || read(t, kept) != `{"a":1}` {
		t.Fatalf("err=%v", err)
	}
	// The other file of the same client is still cleaned.
	if !missing(filepath.Join(h.home, ".claude.json")) {
		t.Error("the MCP file was not cleaned")
	}
}

// A second tool keeps its own hook group and marker block in the same files.
func otherInstall(t *testing.T, h homes) {
	t.Helper()
	settings := filepath.Join(h.claude, "settings.json")
	text := read(t, settings)
	doc, err := parseDoc([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	group := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "hypercoop hook"}}}
	b := []byte(text)
	if hooks := doc.lookup("hooks"); hooks == nil {
		b = appendItem(b, nil, doc, "hooks", map[string]any{"SessionStart": []any{group}})
	} else {
		b = appendItem(b, hooks, hooks.lookup("SessionStart"), "", group)
	}
	put(t, settings, string(b))
	toml := filepath.Join(h.codex, "config.toml")
	put(t, toml, read(t, toml)+"\n# BEGIN hypercoop\n[mcp_servers.hypercoop]\ncommand = \"hypercoop\"\n# END hypercoop\n")
}

func otherRemove(t *testing.T, h homes) {
	t.Helper()
	settings := filepath.Join(h.claude, "settings.json")
	b := []byte(read(t, settings))
	doc, _ := parseDoc(b)
	list := doc.lookup("hooks", "SessionStart")
	for i := range list.items {
		if v := list.items[i].val; strings.Contains(string(b[v.start:v.end]), "hypercoop") {
			b = removeItem(b, list, i)
			break
		}
	}
	put(t, settings, string(b))
	toml := filepath.Join(h.codex, "config.toml")
	s := read(t, toml)
	from := strings.Index(s, "\n# BEGIN hypercoop")
	to := strings.Index(s, "# END hypercoop\n") + len("# END hypercoop\n")
	put(t, toml, s[:from]+s[to:])
}

func TestTwoToolsInEveryOrder(t *testing.T) {
	const settingsText, tomlText = "{\n  \"hooks\": {\n    \"SessionStart\": [\n      {\"hooks\": [{\"command\": \"echo\"}]}\n    ]\n  }\n}\n", "model = \"x\"\n"
	for _, order := range []string{"HhOo", "HhoO", "hHOo", "hHoO"} { // H us, h them; O and o remove
		t.Run(order, func(t *testing.T) {
			h := newHome(t)
			settings, toml := filepath.Join(h.claude, "settings.json"), filepath.Join(h.codex, "config.toml")
			put(t, settings, settingsText)
			put(t, toml, tomlText)
			for _, step := range order {
				switch step {
				case 'H':
					install(t, "claude", "codex")
				case 'h':
					otherInstall(t, h)
				case 'O':
					uninstall(t, "claude", "codex")
					if strings.Contains(read(t, settings)+read(t, toml), "hypercomp") {
						t.Fatalf("ours left: %s%s", read(t, settings), read(t, toml))
					}
				case 'o':
					otherRemove(t, h)
				}
			}
			if got := read(t, settings); got != settingsText {
				t.Errorf("settings: %q", got)
			}
			if got := read(t, toml); got != tomlText {
				t.Errorf("toml: %q", got)
			}
		})
	}
}

func TestCodexBlockKeepsWhatIsNotOurs(t *testing.T) {
	h := newHome(t)
	toml := filepath.Join(h.codex, "config.toml")
	put(t, toml, "a = 1\n")
	install(t, "codex")
	// The client adds a subtable, and another table lands between the markers.
	text := strings.Replace(read(t, toml), codexMCPEndTag, "[mcp_servers.hypercompact-skills.env]\nK = \"v\"\n# theirs\n[other]\nb = [\n  [1],\n]\n"+codexMCPEndTag, 1)
	put(t, toml, text)
	install(t, "codex")
	if got := read(t, toml); got != text {
		t.Fatalf("second install moved things: %q", got)
	}
	if _, err := Install("codex", "user", ".", "compact", "/new/hypercomp"); err != nil {
		t.Fatal(err)
	}
	// With their subtable in it, it is not rewritten for a program it does not run.
	if got := read(t, toml); got != text {
		t.Fatalf("new path: %q", got)
	}
	uninstall(t, "codex")
	if got, want := read(t, toml), "a = 1\n# theirs\n[other]\nb = [\n  [1],\n]\n"; got != want {
		t.Fatalf("got %q", got)
	}
	// Markers lost in a client rewrite: the table is still ours.
	put(t, toml, "a = 1\n\n[mcp_servers.hypercompact-skills]\nargs = [\"skills\", \"mcp\"]\ncommand = \"/x/hypercomp\"\n")
	uninstall(t, "codex")
	if got := read(t, toml); got != "a = 1\n\n" {
		t.Fatalf("unmarked table: %q", got)
	}
	// A table with our name that is not ours is kept.
	own := "[mcp_servers.hypercompact-skills]\ncommand = \"mine\"\n"
	put(t, toml, own)
	if _, err := Install("codex", "user", ".", "compact", testBin); err != nil || read(t, toml) != own {
		t.Fatalf("err=%v %q", err, read(t, toml))
	}
}

func TestEditedEntriesStayAndAreNamed(t *testing.T) {
	for name, edit := range map[string][2]string{
		"prefix":  {`"command": "'`, `"command": "nice '`},
		"timeout": {`"type": "command"`, `"timeout": 5, "type": "command"`},
		"matcher": {`"matcher": "Bash"`, `"matcher": "Bash|Read"`},
		"server":  {`"type": "stdio"`, `"env": {}, "type": "stdio"`},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			install(t, "claude")
			file := filepath.Join(h.claude, "settings.json")
			if name == "server" {
				file = filepath.Join(h.home, ".claude.json")
			}
			text := read(t, file)
			if runtime.GOOS == "windows" && name == "prefix" {
				edit = [2]string{`"command": "& '`, `"command": "nice '`}
			}
			edited := strings.Replace(text, edit[0], edit[1], 1)
			if edited == text {
				t.Fatalf("no edit in %s", text)
			}
			put(t, file, edited)
			install(t, "claude")
			if got := read(t, file); got != edited {
				t.Fatalf("install changed an edited entry: %s", got)
			}
			if notes := Notes("claude", "user", "."); len(notes) == 0 || !strings.Contains(notes[0], file) {
				t.Fatalf("notes: %v", notes)
			}
			uninstall(t, "claude")
			m, err := readJSONMap(file)
			if err != nil || len(editedEvents(m, "handle claude")) == 0 && !editedServer(m) {
				t.Fatalf("edited entry removed: %v %v", m, err)
			}
			if n := strings.Count(read(t, file), "handle claude"); name != "server" && n != 1 {
				t.Fatalf("%d hooks left", n)
			}
		})
	}
}

// listing makes Claude Code answer that it loads these plugins.
func listing(t *testing.T, out string, err error) {
	t.Helper()
	look, list := LookPath, ListPlugins
	t.Cleanup(func() { LookPath, ListPlugins = look, list })
	LookPath = func(string) (string, error) { return "claude", nil }
	ListPlugins = func() ([]byte, error) { return []byte(out), err }
	if err == errNoClaude {
		LookPath = look
	}
}

const listed = `[{"id":"hypercompact@skills-dir","enabled":true}]`

func pluginDir(h homes) string { return filepath.Join(h.claude, "skills", "hypercompact") }

func claudeStatus(t *testing.T) AgentStatus {
	t.Helper()
	look := LookPath
	LookPath = func(string) (string, error) { return "", os.ErrNotExist }
	defer func() { LookPath = look }()
	list, err := InspectStatus("user", ".")
	if err != nil {
		t.Fatal(err)
	}
	return list[slices.IndexFunc(list, func(s AgentStatus) bool { return s.Agent == "claude" })]
}

func TestClaudeGetsAFolderWhenListed(t *testing.T) {
	h := newHome(t)
	listing(t, listed, nil)
	settings, mcp := filepath.Join(h.claude, "settings.json"), filepath.Join(h.home, ".claude.json")
	put(t, settings, "{\"a\":1}")
	put(t, mcp, "{broken")
	install(t, "claude")
	if read(t, settings) != "{\"a\":1}" || read(t, mcp) != "{broken" {
		t.Fatal("shared files were changed")
	}
	for _, f := range []string{".claude-plugin/plugin.json", "hooks/hooks.json", ".mcp.json"} {
		if missing(filepath.Join(pluginDir(h), filepath.FromSlash(f))) {
			t.Fatalf("missing %s", f)
		}
	}
	if st := claudeStatus(t); !st.Installed || !st.MCPInstalled || st.ConfigPath != pluginDir(h) || st.DisabledIn != "" {
		t.Fatalf("status: %+v", st)
	}
	if _, err := InstallSkill("claude", "user", "."); err != nil {
		t.Fatal(err)
	}
	install(t, "claude")
	put(t, mcp, "{}")
	uninstall(t, "claude")
	if err := UninstallSkill("claude", "user", "."); err != nil {
		t.Fatal(err)
	}
	if !missing(pluginDir(h)) || read(t, settings) != "{\"a\":1}" {
		t.Fatal("folder stays or settings changed")
	}
}

func TestUnlistedFolderFallsBackToInsertion(t *testing.T) {
	for name, answer := range map[string]struct {
		out string
		err error
	}{
		"other plugin": {`[{"id":"x@skills-dir"}]`, nil},
		"too old":      {"", nil},
		"no claude":    {"", errNoClaude},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			listing(t, answer.out, answer.err)
			install(t, "claude")
			if !missing(pluginDir(h)) || !strings.Contains(read(t, filepath.Join(h.claude, "settings.json")), "handle claude") {
				t.Fatal("expected an insertion")
			}
		})
	}
}

func TestMovingBetweenTheForms(t *testing.T) {
	h := newHome(t)
	settings, mcp := filepath.Join(h.claude, "settings.json"), filepath.Join(h.home, ".claude.json")
	text := "{\n  \"permissions\": {\"allow\": [\"mcp__hypercompact-skills__skill_open\"]}\n}\n"
	put(t, settings, text)
	if _, err := Install("claude", "user", ".", "observe", testBin); err != nil {
		t.Fatal(err)
	}
	listing(t, `{"installed":[{"name":"hypercompact@skills-dir"}]}`, nil)
	if _, err := Install("claude", "user", ".", InstalledMode("claude", "user", "."), testBin); err != nil {
		t.Fatal(err)
	}
	if read(t, settings) != text || !missing(mcp) {
		t.Fatalf("old entries stay: %s", read(t, settings))
	}
	if st := claudeStatus(t); st.Mode != "observe" {
		t.Fatalf("mode: %+v", st)
	}
	if notes := strings.Join(Notes("claude", "user", "."), "\n"); !strings.Contains(notes, newToolPrefix) || !strings.Contains(notes, settings) {
		t.Fatalf("notes: %s", notes)
	}
	// A claude that cannot be run keeps the folder.
	listing(t, "", errNoClaude)
	install(t, "claude")
	if missing(pluginDir(h)) || read(t, settings) != text {
		t.Fatal("folder not kept")
	}
	if _, err := Install("claude", "user", ".", "compact", testBin, true); err != nil {
		t.Fatal(err)
	}
	if !missing(pluginDir(h)) || !strings.Contains(read(t, settings), "handle claude") {
		t.Fatal("--in-settings did not move back")
	}
}

func TestDisabledPluginStaysDisabled(t *testing.T) {
	h := newHome(t)
	listing(t, `[{"id":"hypercompact@skills-dir","enabled":false}]`, nil)
	settings := filepath.Join(h.claude, "settings.json")
	text := `{"enabledPlugins":{"hypercompact@skills-dir":false}}`
	put(t, settings, text)
	install(t, "claude")
	if st := claudeStatus(t); !st.Installed || st.DisabledIn != settings {
		t.Fatalf("status: %+v", st)
	}
	uninstall(t, "claude")
	if read(t, settings) != text || !strings.Contains(strings.Join(Notes("claude", "user", "."), "\n"), settings) {
		t.Fatal("the line must stay and be named")
	}
}

func TestForeignAndEditedFolders(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, dir string){
		"plugin": func(t *testing.T, dir string) {
			put(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"hypercompact"}`)
		},
		"skill": func(t *testing.T, dir string) { put(t, filepath.Join(dir, "SKILL.md"), "mine") },
		"link": func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
				t.Fatal(err)
			}
			target := t.TempDir()
			put(t, filepath.Join(target, ".claude-plugin", "plugin.json"), `{"name":"hypercompact"}`)
			if err := os.Symlink(target, dir); err != nil {
				t.Skip("links unavailable:", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			listing(t, listed, nil)
			prepare(t, pluginDir(h))
			if _, err := Install("claude", "user", ".", "compact", testBin); err == nil {
				t.Fatal("installed over a foreign folder")
			}
			if !missing(filepath.Join(h.claude, "settings.json")) || !missing(filepath.Join(pluginDir(h), "hooks")) {
				t.Fatal("something was written")
			}
			uninstall(t, "claude")
			if err := UninstallSkill("claude", "user", "."); err != nil {
				t.Fatal(err)
			}
			if name == "skill" && read(t, filepath.Join(pluginDir(h), "SKILL.md")) != "mine" {
				t.Fatal("the user's skill was removed")
			}
			if missing(pluginDir(h)) {
				t.Fatal("foreign folder removed")
			}
		})
	}
	h := newHome(t)
	listing(t, listed, nil)
	install(t, "claude")
	hooks := filepath.Join(pluginDir(h), "hooks", "hooks.json")
	edited := strings.Replace(read(t, hooks), `"type": "command"`, `"timeout": 1, "type": "command"`, 1)
	put(t, hooks, edited)
	uninstall(t, "claude")
	if read(t, hooks) != edited || !missing(filepath.Join(pluginDir(h), ".claude-plugin")) || !missing(filepath.Join(pluginDir(h), ".mcp.json")) {
		t.Fatal("expected only the edited file to stay")
	}
	if notes := strings.Join(Notes("claude", "user", "."), "\n"); !strings.Contains(notes, hooks) {
		t.Fatalf("notes: %s", notes)
	}
}

func TestPluginHookIsShadowedBySettings(t *testing.T) {
	h := newHome(t)
	project := filepath.Join(h.home, "repo")
	input := func(event string) []byte {
		return []byte(fmt.Sprintf(`{"hook_event_name":%q,"cwd":%q}`, event, project))
	}
	group := `{"hooks":{"PreToolUse":[{"hooks":[{"command":"/x/hypercomp handle claude"}]}]}}`
	for _, file := range []string{
		filepath.Join(h.claude, "settings.json"),
		filepath.Join(project, ".claude", "settings.json"),
		filepath.Join(project, ".claude", "settings.local.json"),
	} {
		put(t, file, group)
		t.Setenv("CLAUDE_PLUGIN_ROOT", "")
		if PluginHookShadowed(input("PreToolUse")) {
			t.Fatal("a settings hook is never shadowed")
		}
		t.Setenv("CLAUDE_PLUGIN_ROOT", pluginDir(h))
		if !PluginHookShadowed(input("PreToolUse")) || PluginHookShadowed(input("PostToolUse")) {
			t.Fatalf("shadowing with %s", file)
		}
		os.Remove(file)
	}
}

func TestListPluginsReadsClaude(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script as a stand-in for claude")
	}
	look := LookPath
	t.Cleanup(func() { LookPath = look })
	// ListPlugins is replaced for every other test.
	for script, want := range map[string]struct {
		out string
		err error
	}{
		`[ "$*" = "plugin list --json" ] && echo '[]'`: {"[]\n", nil},
		"exit 1": {"", nil},
	} {
		bin := filepath.Join(t.TempDir(), "claude")
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		LookPath = func(string) (string, error) { return bin, nil }
		out, err := realListPlugins()
		if string(out) != want.out || err != want.err {
			t.Errorf("%s: %q %v", script, out, err)
		}
	}
	LookPath = look
	if _, err := realListPlugins(); err != errNoClaude {
		t.Errorf("no claude: %v", err)
	}
}

func TestCodexTextInsideStringsIsNotOurs(t *testing.T) {
	sample := "# BEGIN hypercompact-skills MCP\n[mcp_servers.hypercompact-skills]\ncommand = \"x\"\nargs = [\"skills\", \"mcp\"]\n# END hypercompact-skills MCP\n"
	for name, text := range map[string]string{
		"basic":   "developer_instructions = \"\"\"\nsay \\\"\"\" then:\n" + sample + "\n\"\"\"\n",
		"literal": "developer_instructions = '''\n" + sample + "'''\n",
		"quotes":  "a = \"'''\" # \"\"\"\nb = '\"\"\"'\nc = \"\"\"one line\"\"\"\"\nd = \"\"\"\n[mcp_servers.hypercompact-skills]\n\"\"\"\n",
	} {
		for eol, end := range map[string]string{"lf": "\n", "crlf": "\r\n"} {
			t.Run(name+" "+eol, func(t *testing.T) {
				h := newHome(t)
				toml := filepath.Join(h.codex, "config.toml")
				want := strings.ReplaceAll(text, "\n", end)
				put(t, toml, want)
				if isMCPInstalled("codex", "user", ".") {
					t.Fatal("a sample counts as installed")
				}
				uninstall(t, "codex")
				if got := read(t, toml); got != want {
					t.Fatalf("uninstall before install: %q", got)
				}
				install(t, "codex")
				if got := read(t, toml); !strings.HasPrefix(got, want) || strings.Count(got, codexMCPBeginTag) != strings.Count(want, codexMCPBeginTag)+1 || !isMCPInstalled("codex", "user", ".") {
					t.Fatalf("installed: %q", got)
				}
				uninstall(t, "codex")
				if got := read(t, toml); got != want {
					t.Fatalf("want %q\ngot  %q", want, got)
				}
			})
		}
	}
	h := newHome(t)
	toml := filepath.Join(h.codex, "config.toml")
	broken := "a = \"\"\"\n" + sample
	put(t, toml, broken)
	for what, run := range map[string]func() error{
		"install":   func() error { _, err := Install("codex", "user", ".", "compact", testBin); return err },
		"uninstall": func() error { _, err := Uninstall("codex", "user", "."); return err },
	} {
		if err := run(); err == nil || !strings.Contains(err.Error(), toml) || read(t, toml) != broken {
			t.Errorf("%s: err=%v file=%q", what, err, read(t, toml))
		}
	}
}

func TestLauncherShadowsOnlyWhatItRuns(t *testing.T) {
	newHome(t)
	plugin := hookGroups("claude", "compact", testBin)
	launcher := LauncherHooks(testBin, "compact")
	for event := range plugin {
		if launcher[event] == nil {
			t.Errorf("%s is not in the launcher's list", event)
		}
	}
	input := func(event, source, tool string) []byte {
		return []byte(fmt.Sprintf(`{"hook_event_name":%q,"source":%q,"tool_name":%q}`, event, source, tool))
	}
	cases := []struct {
		event, source, tool string
		launched            bool
	}{
		{"SessionStart", "compact", "", true},
		{"SessionStart", "startup", "", false},
		{"PreToolUse", "", "Bash", true},
		{"PostToolUse", "", "mcp__a__b", true},
		{"PostToolUseFailure", "", "Bash", true},
		{"PostToolUseFailure", "", "Read", false},
		{"PreCompact", "", "", true},
		{"PostCompact", "", "", true},
		{"Stop", "", "", false},
	}
	t.Setenv("CLAUDE_PLUGIN_ROOT", "x")
	for _, c := range cases {
		t.Setenv(LauncherEnv, "1")
		if got := PluginHookShadowed(input(c.event, c.source, c.tool)); got != c.launched {
			t.Errorf("%+v: %v", c, got)
		}
		t.Setenv(LauncherEnv, "")
		if PluginHookShadowed(input(c.event, c.source, c.tool)) {
			t.Errorf("%+v: shadowed without the launcher", c)
		}
	}
	t.Setenv("CLAUDE_PLUGIN_ROOT", "")
	t.Setenv(LauncherEnv, "1")
	if PluginHookShadowed(input("PreCompact", "", "")) {
		t.Error("a hook that is not the plugin's is never shadowed")
	}
}
