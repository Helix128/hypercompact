package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	skillsMCPName    = "hypercompact-skills"
	codexMCPBeginTag = "# BEGIN hypercompact-skills MCP"
	codexMCPEndTag   = "# END hypercompact-skills MCP"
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
		if err := upsertJSONMCP(path, selfBin); err != nil {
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
		return strings.Contains(string(b), "[mcp_servers."+skillsMCPName+"]")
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

func upsertJSONMCP(path, selfBin string) error {
	return modifyJSON(path, func(rootDoc map[string]any) error {
		servers, ok := rootDoc["mcpServers"].(map[string]any)
		if !ok || servers == nil {
			servers = map[string]any{}
		}
		servers[skillsMCPName] = map[string]any{
			"type":    "stdio",
			"command": selfBin,
			"args":    []string{"skills", "mcp"},
		}
		rootDoc["mcpServers"] = servers
		return nil
	})
}

func removeJSONMCP(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return modifyJSON(path, func(rootDoc map[string]any) error {
		servers, ok := rootDoc["mcpServers"].(map[string]any)
		if _, exists := servers[skillsMCPName]; !ok || !exists {
			return errNoChange
		}
		delete(servers, skillsMCPName)
		if len(servers) == 0 {
			delete(rootDoc, "mcpServers")
		}
		return nil
	})
}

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
	var existing string
	eol := "\n"
	if b, err := os.ReadFile(path); err == nil {
		existing = stripTOMLBlock(string(b))
		eol = lineEnding(string(b))
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	for _, r := range selfBin {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("binary path contains a control character: %q", selfBin)
		}
	}
	escaped := strings.ReplaceAll(selfBin, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	block := fmt.Sprintf("%s\n[mcp_servers.%s]\ncommand = \"%s\"\nargs = [\"skills\", \"mcp\"]\n%s\n",
		codexMCPBeginTag, skillsMCPName, escaped, codexMCPEndTag)
	block = strings.ReplaceAll(block, "\n", eol)

	trimmed := strings.TrimRight(existing, "\r\n")
	var content string
	if trimmed == "" {
		content = block
	} else {
		content = trimmed + eol + eol + block
	}
	return writeAtomicText(path, content)
}

func removeCodexTOMLMCP(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	orig := string(b)
	cleaned := stripTOMLBlock(orig)
	if cleaned == orig {
		return nil
	}
	return writeAtomicText(path, cleaned)
}

// stripTOMLBlock removes Hypercompact's block and leaves every other line as it
// is. Text without the block comes back unchanged.
func stripTOMLBlock(s string) string {
	if !strings.Contains(s, codexMCPBeginTag) {
		return s
	}
	lines := strings.Split(s, "\n")
	var out []string
	inBlock := false
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == codexMCPBeginTag {
			inBlock = true
			continue
		}
		if inBlock {
			if trimmed == codexMCPEndTag {
				inBlock = false
			}
			continue
		}
		out = append(out, ln)
	}
	res := strings.TrimRight(strings.Join(out, "\n"), "\r\n")
	if res != "" {
		res += lineEnding(s)
	}
	return res
}

func writeAtomicText(path, content string) error {
	return writeAtomicBytes(path, []byte(content))
}
