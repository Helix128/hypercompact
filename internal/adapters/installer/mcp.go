package installer

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	skillsMCPName    = "hypercompact-skills"
	codexMCPBeginTag = "# BEGIN hypercompact-skills MCP"
	codexMCPEndTag   = "# END hypercompact-skills MCP"
	// noHooks is a command marker that matches nothing: only the server is ours.
	noHooks = "no hooks"
)

func mcpConfigPath(agent, scope, projectDir string) (string, error) {
	if scope != "user" && scope != "project" {
		return "", errors.New("scope must be user or project")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch agent {
	case "claude":
		if scope == "project" {
			return filepath.Join(projectDir, ".mcp.json"), nil
		}
		if cfg := os.Getenv("CLAUDE_CONFIG_DIR"); cfg != "" {
			return filepath.Join(cfg, ".claude.json"), nil
		}
		return filepath.Join(home, ".claude.json"), nil
	case "codex":
		if scope == "project" {
			return filepath.Join(projectDir, ".codex", "config.toml"), nil
		}
		if cfg := os.Getenv("CODEX_HOME"); cfg != "" {
			return filepath.Join(cfg, "config.toml"), nil
		}
		return filepath.Join(home, ".codex", "config.toml"), nil
	case "agy":
		pluginDir, err := configPath("agy", scope, projectDir)
		if err != nil {
			return "", err
		}
		return filepath.Join(pluginDir, "mcp_config.json"), nil
	case "opencode":
		// The plugin registers the server through an MCP transform.
		return configPath("opencode", scope, projectDir)
	default:
		return "", fmt.Errorf("unknown agent %q", agent)
	}
}

func installMCP(agent, scope, projectDir, selfBin string) error {
	path, err := mcpConfigPath(agent, scope, projectDir)
	if err != nil {
		return err
	}

	switch agent {
	case "claude":
		return upsertJSONMCP(path, selfBin)
	case "agy":
		// The plugin's own file is written with the rest of the plugin.
		if scope == "user" {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				geminiSettings := filepath.Join(home, ".gemini", "settings.json")
				if _, err := os.Stat(geminiSettings); err == nil {
					if err := upsertJSONMCP(geminiSettings, selfBin); err != nil {
						return err
					}
				}
			}
		}
		return nil
	case "codex":
		return upsertCodexTOMLMCP(path, selfBin)
	case "opencode":
		return nil
	default:
		return fmt.Errorf("unknown agent %q", agent)
	}
}

func uninstallMCP(agent, scope, projectDir string) error {
	path, err := mcpConfigPath(agent, scope, projectDir)
	if err != nil {
		return err
	}

	switch agent {
	case "claude":
		return removeJSONMCP(path)
	case "agy":
		if scope == "user" {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				geminiSettings := filepath.Join(home, ".gemini", "settings.json")
				if _, err := os.Stat(geminiSettings); err == nil {
					if err := removeJSONMCP(geminiSettings); err != nil {
						return err
					}
				}
			}
		}
		return nil
	case "codex":
		return removeCodexTOMLMCP(path)
	case "opencode":
		return nil
	default:
		return fmt.Errorf("unknown agent %q", agent)
	}
}

func isMCPInstalled(agent, scope, projectDir string) bool {
	path, err := mcpConfigPath(agent, scope, projectDir)
	if err != nil {
		return false
	}
	if agent == "opencode" {
		b, err := os.ReadFile(path)
		return err == nil && strings.Contains(string(b), opencodeMarker) && strings.Contains(string(b), skillsMCPName)
	}
	if agent == "codex" {
		b, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		m, err := decodeTOML(b)
		server, _ := codexServer(m)
		return err == nil && ourProgram(server)
	}
	if hasJSONMCP(path) {
		return true
	}
	if agent == "agy" && scope == "user" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if hasJSONMCP(filepath.Join(home, ".gemini", "settings.json")) {
				return true
			}
		}
	}
	return false
}

func mcpServer(selfBin string) map[string]any {
	return map[string]any{"type": "stdio", "command": selfBin, "args": []any{"skills", "mcp"}}
}

func upsertJSONMCP(path, selfBin string) error {
	want := mcpServer(selfBin)
	return insertJSON(path, noHooks, "", func(b []byte, doc *node, m map[string]any) ([]byte, error) {
		v, has := m["mcpServers"]
		servers, ok := v.(map[string]any)
		if has && !ok {
			return nil, errors.New(`"mcpServers" is not an object`)
		}
		// One that the user edited stays.
		if editedServer(m) || reflect.DeepEqual(servers[skillsMCPName], any(want)) {
			return b, nil
		}
		n := doc.lookup("mcpServers")
		switch {
		case n == nil:
			return appendItem(b, nil, doc, "mcpServers", map[string]any{skillsMCPName: want}), nil
		case n.member(skillsMCPName) < 0:
			return appendItem(b, doc, n, skillsMCPName, want), nil
		}
		return replaceValue(b, n.lookup(skillsMCPName), want), nil
	})
}

func removeJSONMCP(path string) error { return cleanJSON(path, noHooks) }

func hasJSONMCP(path string) bool {
	rootDoc, err := readJSONMap(path)
	if err != nil {
		return false
	}
	servers, ok := rootDoc["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		return false
	}
	return ourProgram(servers[skillsMCPName])
}

func upsertCodexTOMLMCP(path, selfBin string) error {
	for _, r := range selfBin {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("binary path contains a control character: %q", selfBin)
		}
	}
	escaped := strings.ReplaceAll(selfBin, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	command := fmt.Sprintf("command = \"%s\"", escaped)
	return editShared(path, change{
		edit: func(orig []byte, _ bool, r record) ([]byte, bool, error) {
			m, err := decodeTOML(orig)
			if err != nil {
				return nil, false, err
			}
			s := string(orig)
			lines, err := tomlLines(s)
			if err != nil {
				return nil, false, err
			}
			server, found := codexServer(m)
			// One that the user wrote or edited stays, and is named.
			if found && (!ourCodexTable(server, lines, r, selfBin) || server.(map[string]any)["command"] == selfBin) {
				return orig, false, nil
			}
			eol := lineEnding(s)
			var out []byte
			if found {
				for i, l := range lines {
					if l.kind == tomlOurs && !l.inString && strings.HasPrefix(strings.TrimSpace(l.text), "command") {
						lines[i].text = command + eol
						out = []byte(joinTOML(lines))
						break
					}
				}
			} else {
				if _, ok := m["mcp_servers"].(map[string]any); m["mcp_servers"] != nil && !ok || inlineServers(lines) {
					return nil, false, errors.New("mcp_servers is not written as tables, so nothing can be added to it; write it as [mcp_servers.NAME] tables")
				}
				// Markers left without a table go before the new block.
				s = joinTOML(slices.DeleteFunc(lines, func(l tomlLine) bool { return l.kind == tomlMarker }))
				switch {
				case s == "":
				case strings.HasSuffix(s, "\n"):
					s += eol
				default:
					s += eol + eol
				}
				block := fmt.Sprintf("%s\n[mcp_servers.%s]\n%s\nargs = [\"skills\", \"mcp\"]\n%s\n",
					codexMCPBeginTag, skillsMCPName, command, codexMCPEndTag)
				out = []byte(s + strings.ReplaceAll(block, "\n", eol))
			}
			if m, err = decodeTOML(out); err == nil {
				if server, _ = codexServer(m); server == nil || server.(map[string]any)["command"] != selfBin {
					err = errUneditable
				}
			}
			if err != nil {
				return nil, false, err
			}
			return out, false, nil
		},
		check: checkTOML,
		ours:  hasTOMLBlock,
	})
}

var errUneditable = fmt.Errorf("[mcp_servers.%s] is written in a way Hypercompact cannot edit", skillsMCPName)

func removeCodexTOMLMCP(path string) error {
	return editShared(path, change{
		edit: func(orig []byte, existed bool, r record) ([]byte, bool, error) {
			if !existed {
				return nil, true, nil
			}
			m, err := decodeTOML(orig)
			if err != nil {
				return nil, false, err
			}
			lines, err := tomlLines(string(orig))
			if err != nil {
				return nil, false, err
			}
			if server, found := codexServer(m); found && !ourCodexTable(server, lines, r, self()) {
				return orig, false, nil
			}
			var kept []tomlLine
			removed, atEnd := false, false
			for _, l := range lines {
				if l.kind == tomlOther {
					kept, atEnd = append(kept, l), false
					continue
				}
				// The empty line before the block is the one install added.
				if n := len(kept); !removed && strings.TrimSpace(l.text) == codexMCPBeginTag && n > 0 && strings.TrimSpace(kept[n-1].text) == "" {
					kept = kept[:n-1]
				}
				removed, atEnd = true, true
			}
			out := joinTOML(kept)
			if m, err = decodeTOML([]byte(out)); err != nil {
				return nil, false, err
			}
			if _, found := codexServer(m); found {
				return nil, false, errUneditable
			}
			if atEnd && r.found && len(r.text) > 0 && out == string(r.text)+lineEnding(string(orig)) {
				out = string(r.text)
			}
			// A file we created goes when nothing but a byte order mark is left.
			return []byte(out), r.absent && strings.TrimPrefix(out, bom) == "", nil
		},
		check:    checkTOML,
		ours:     hasTOMLBlock,
		removing: true,
	})
}

// hasTOMLBlock reports whether the file holds our markers or a release table.
func hasTOMLBlock(b []byte) bool {
	lines, err := tomlLines(string(b))
	if err != nil {
		return false
	}
	m, err := decodeTOML(b)
	server, found := codexServer(m)
	return err == nil && found && releaseTable(server, lines) || slices.ContainsFunc(lines, func(l tomlLine) bool { return l.kind == tomlMarker })
}

func decodeTOML(b []byte) (map[string]any, error) {
	var m map[string]any
	_, err := toml.Decode(string(b), &m)
	return m, err
}

// codexServer is the server with our name, however it is spelled.
func codexServer(m map[string]any) (any, bool) {
	servers, _ := m["mcp_servers"].(map[string]any)
	v, ok := servers[skillsMCPName]
	return v, ok
}

// releaseTable reports whether the table's own keys are as a release wrote
// them: under our plain header, and the JSON rule holds. Subtables are judged by
// ourCodexTable. The user's approvals of our tools may also be written inline.
func releaseTable(v any, lines []tomlLine) bool {
	table, ok := v.(map[string]any)
	if !ok {
		return false
	}
	var section strings.Builder
	inside := false
	for _, l := range lines {
		if l.header {
			inside = isOurHeader(l)
		}
		if inside {
			section.WriteString(l.text)
		}
	}
	m, err := decodeTOML([]byte(section.String()))
	if err != nil {
		return false
	}
	written, found := codexServer(m)
	if !found {
		return false
	}
	if keys, ok := written.(map[string]any); ok {
		if _, ok := keys["tools"].(map[string]any); ok {
			delete(keys, "tools")
		}
	}
	own := map[string]any{}
	for key, v := range table {
		if _, sub := v.(map[string]any); !sub {
			own[key] = v
		}
	}
	return releaseServer(written) && releaseServer(own)
}

// moreThanWritten reports a key or subtable that no release writes. Codex adds
// "tools" itself, to keep the approvals of our tools.
func moreThanWritten(v any) bool {
	table, _ := v.(map[string]any)
	for key := range table {
		if key != "command" && key != "args" && key != "type" && key != "tools" {
			return true
		}
	}
	return false
}

// ourCodexTable reports whether the entry may be changed or removed. One with
// more in it than a release writes is ours only if the copy from before our
// first change shows that an install wrote the entry and the rest came later, and
// it still runs program, the one being installed or removed. No copy does not
// show that.
func ourCodexTable(v any, lines []tomlLine, r record, program string) bool {
	if !releaseTable(v, lines) {
		return false
	}
	if !moreThanWritten(v) {
		return true
	}
	command, _ := v.(map[string]any)["command"].(string)
	if !r.found || !sameProgram(command, program) {
		return false
	}
	m, err := decodeTOML(r.text)
	before, had := codexServer(m)
	if err != nil || !had {
		return err == nil
	}
	old, err := tomlLines(string(r.text))
	return err == nil && releaseTable(before, old) && !moreThanWritten(before)
}

// Executable is the program that is running, which an uninstall removes. Tests
// replace it.
var Executable = os.Executable

func self() string {
	path, _ := Executable()
	return path
}

// sameProgram reports whether two paths lead to one program.
func sameProgram(a, b string) bool {
	if a == b {
		return true
	}
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}

func editedCodexServer(path string) (any, bool) {
	b, _, err := readFile(path)
	if err != nil {
		return nil, false
	}
	lines, err := tomlLines(string(b))
	if err != nil {
		return nil, false
	}
	r, err := loadRecord(path)
	if err != nil {
		return nil, false
	}
	m, err := decodeTOML(b)
	server, found := codexServer(m)
	return server, err == nil && found && !ourCodexTable(server, lines, r, self())
}

// inlineServers reports mcp_servers defined as a value of the root table. TOML
// forbids adding to it, which the parser does not enforce. Each key is read by
// the parser, so every spelling of it counts.
func inlineServers(lines []tomlLine) bool {
	for _, l := range lines {
		if l.header {
			break
		}
		for i := 0; !l.inString && i < len(l.text); i++ {
			if l.text[i] != '=' {
				continue
			}
			if m, err := decodeTOML([]byte(l.text[:i] + "= 0")); err == nil {
				if v, ok := m["mcp_servers"]; ok {
					_, table := v.(map[string]any)
					return !table
				}
				break
			}
		}
	}
	return false
}

// comparable makes decoded TOML values equal when the text means the same.
func comparable(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for key, child := range v {
			v[key] = comparable(child)
		}
	case []map[string]any:
		for _, child := range v {
			comparable(child)
		}
	case []any:
		for i, child := range v {
			v[i] = comparable(child)
		}
	case float64:
		if math.IsNaN(v) {
			return "nan float"
		}
	case time.Time:
		return "time " + v.Format(time.RFC3339Nano) + " " + v.Location().String()
	}
	return v
}

const (
	tomlOther  = iota // someone else's, comments and empty lines included
	tomlMarker        // one of our marker comments
	tomlOurs          // a header or key of our table or its subtables
)

type tomlLine struct {
	text     string // with its line ending
	kind     int
	inString bool // it starts inside a multi-line string
	header   bool // it is a table header
}

func joinTOML(lines []tomlLine) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.text)
	}
	return b.String()
}

// isOurHeader reports a header of our table, whoever wrote it.
func isOurHeader(l tomlLine) bool {
	return !l.inString && strings.HasPrefix(strings.TrimSpace(l.text), "[mcp_servers."+skillsMCPName+"]")
}

// scanTOML reads one line that starts inside the multi-line string opened by
// open, or outside one if open is empty. It returns the string still open at
// the end of the line and how many brackets the line left open.
func scanTOML(line, open string) (string, int) {
	depth := 0
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case open != "":
			if c == '\\' && open == `"""` {
				i++
			} else if strings.HasPrefix(line[i:], open) {
				// Up to two more quotes may belong to the string itself.
				for i += 2; i+1 < len(line) && line[i+1] == open[0]; i++ {
				}
				open = ""
			}
		case c == '#':
			return "", depth
		case strings.HasPrefix(line[i:], `"""`) || strings.HasPrefix(line[i:], "'''"):
			open = line[i : i+3]
			i += 2
		case c == '"' || c == '\'':
			for i++; i < len(line) && line[i] != c; i++ {
				if line[i] == '\\' && c == '"' {
					i++
				}
			}
		case c == '[':
			depth++
		case c == ']':
			depth--
		}
	}
	return open, depth
}

// tomlLines tells our lines from the rest. The markers are only comments, so
// whatever someone else put between them is theirs. A table with our name is
// ours to edit; whether it is ours at all is read from the decoded document.
// Text inside a multi-line string is never a marker or a header.
func tomlLines(s string) ([]tomlLine, error) {
	var lines []tomlLine
	var brackets []int // left open by each line
	open := ""
	// A byte order mark is a line of its own, so that removing ours keeps it.
	if rest, ok := strings.CutPrefix(s, bom); ok {
		s, lines, brackets = rest, []tomlLine{{text: bom}}, []int{0}
	}
	for _, text := range strings.SplitAfter(s, "\n") {
		if text == "" {
			continue
		}
		l := tomlLine{text: text, inString: open != ""}
		var left int
		open, left = scanTOML(text, open)
		brackets = append(brackets, left)
		lines = append(lines, l)
	}
	if open != "" {
		return nil, fmt.Errorf("it cannot be parsed: a %s string is never closed", open)
	}
	inTable, depth := false, 0
	for i, l := range lines {
		line := strings.TrimSpace(l.text)
		if !l.inString {
			switch {
			case line == codexMCPBeginTag || line == codexMCPEndTag:
				lines[i].kind = tomlMarker
				continue
			case line == "" || strings.HasPrefix(line, "#"):
				continue
			case depth == 0 && strings.HasPrefix(line, "["):
				lines[i].header = true
				inTable = isOurHeader(l) || strings.HasPrefix(line, "[mcp_servers."+skillsMCPName+".")
			}
		}
		depth = max(0, depth+brackets[i])
		if inTable {
			lines[i].kind = tomlOurs
		}
	}
	return lines, nil
}

// checkTOML parses both texts and refuses a change to any value but our server,
// or to any line that is not ours.
func checkTOML(orig, out []byte) error {
	var docs [2]map[string]any
	for i, b := range [][]byte{orig, out} {
		m, err := decodeTOML(b)
		if err != nil {
			return err
		}
		if servers, ok := m["mcp_servers"].(map[string]any); ok {
			delete(servers, skillsMCPName)
			if len(servers) == 0 {
				delete(m, "mcp_servers")
			}
		}
		comparable(m)
		docs[i] = m
	}
	if !reflect.DeepEqual(docs[0], docs[1]) {
		return errors.New("the change would have touched settings that are not Hypercompact's")
	}
	var texts [2]string
	for i, b := range [][]byte{orig, out} {
		lines, err := tomlLines(string(b))
		if err != nil {
			return err
		}
		var kept []string
		for _, l := range lines {
			if line := strings.TrimRight(l.text, "\r\n"); l.kind == tomlOther && (line != "" || l.inString) {
				kept = append(kept, line)
			}
		}
		texts[i] = strings.Join(kept, "\n")
	}
	if texts[0] != texts[1] {
		return errors.New("the change would have touched settings that are not Hypercompact's")
	}
	return nil
}
