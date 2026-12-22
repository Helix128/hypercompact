package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
		// The plugin folder is ours, so its file is written whole.
		if err := writeAtomicJSON(path, map[string]any{"mcpServers": map[string]any{skillsMCPName: mcpServer(selfBin)}}); err != nil {
			return err
		}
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
		lines, err := tomlLines(string(b))
		return err == nil && slices.ContainsFunc(lines, isOurHeader)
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
	_, exists := servers[skillsMCPName]
	return exists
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
		edit: func(orig []byte, _ bool, _ record) ([]byte, bool, error) {
			s := string(orig)
			eol := lineEnding(s)
			lines, err := tomlLines(s)
			if err != nil {
				return nil, false, err
			}
			table := false
			for i, l := range lines {
				table = table || isOurHeader(l)
				if l.kind == tomlOurs && !l.inString && strings.HasPrefix(strings.TrimSpace(l.text), "command") {
					if strings.TrimSpace(l.text) != command {
						lines[i].text = command + eol
					}
					return []byte(joinTOML(lines)), false, nil
				}
			}
			if table {
				return nil, false, fmt.Errorf("it has a [mcp_servers.%s] that Hypercompact did not write", skillsMCPName)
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
			return []byte(s + strings.ReplaceAll(block, "\n", eol)), false, nil
		},
		check: checkTOML,
		ours:  hasTOMLBlock,
	})
}

func removeCodexTOMLMCP(path string) error {
	return editShared(path, change{
		edit: func(orig []byte, existed bool, r record) ([]byte, bool, error) {
			if !existed {
				return nil, true, nil
			}
			lines, err := tomlLines(string(orig))
			if err != nil {
				return nil, false, err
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
			if atEnd && r.found && len(r.text) > 0 && out == string(r.text)+lineEnding(string(orig)) {
				out = string(r.text)
			}
			return []byte(out), r.absent && out == "", nil
		},
		check:    checkTOML,
		ours:     hasTOMLBlock,
		removing: true,
	})
}

func hasTOMLBlock(b []byte) bool {
	lines, err := tomlLines(string(b))
	return err == nil && slices.ContainsFunc(lines, func(l tomlLine) bool { return l.kind != tomlOther })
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
// ours when the markers are there or it runs our command. Text inside a
// multi-line string is never a marker or a header.
func tomlLines(s string) ([]tomlLine, error) {
	var lines []tomlLine
	var brackets []int // left open by each line
	open, ours := "", false
	for _, text := range strings.SplitAfter(s, "\n") {
		if text == "" {
			continue
		}
		l := tomlLine{text: text, inString: open != ""}
		var left int
		open, left = scanTOML(text, open)
		brackets = append(brackets, left)
		if line := strings.TrimSpace(text); !l.inString {
			ours = ours || line == codexMCPBeginTag || !strings.HasPrefix(line, "#") && strings.Contains(line, `["skills", "mcp"]`)
		}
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
				inTable = ours && (isOurHeader(l) || strings.HasPrefix(line, "[mcp_servers."+skillsMCPName+"."))
			}
		}
		depth = max(0, depth+brackets[i])
		if inTable {
			lines[i].kind = tomlOurs
		}
	}
	return lines, nil
}

// checkTOML compares everything that is not ours, line by line.
func checkTOML(orig, out []byte) error {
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
