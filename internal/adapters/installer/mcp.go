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
	default:
		return fmt.Errorf("unknown agent %q", agent)
	}
}

func isMCPInstalled(agent, scope, projectDir string) bool {
	path, err := mcpConfigPath(agent, scope, projectDir)
	if err != nil {
		return false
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
	rootDoc, err := readJSONMap(path)
	if err != nil {
		return err
	}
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
	return writeAtomicJSON(path, rootDoc)
}

func removeJSONMCP(path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	rootDoc, err := readJSONMap(path)
	if err != nil {
		return err
	}
	servers, ok := rootDoc["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		return nil
	}
	if _, exists := servers[skillsMCPName]; !exists {
		return nil
	}
	delete(servers, skillsMCPName)
	if len(servers) == 0 {
		delete(rootDoc, "mcpServers")
	} else {
		rootDoc["mcpServers"] = servers
	}
	return writeAtomicJSON(path, rootDoc)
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
	if b, err := os.ReadFile(path); err == nil {
		existing = stripTOMLBlock(string(b))
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	escaped := strings.ReplaceAll(selfBin, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	block := fmt.Sprintf("%s\n[mcp_servers.%s]\ncommand = \"%s\"\nargs = [\"skills\", \"mcp\"]\n%s\n",
		codexMCPBeginTag, skillsMCPName, escaped, codexMCPEndTag)

	trimmed := strings.TrimRight(existing, "\r\n")
	var content string
	if trimmed == "" {
		content = block
	} else {
		content = trimmed + "\n\n" + block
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
	if strings.TrimSpace(cleaned) != "" && !strings.HasSuffix(cleaned, "\n") {
		cleaned += "\n"
	}
	return writeAtomicText(path, cleaned)
}

func stripTOMLBlock(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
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
	res := strings.Join(out, "\n")
	res = strings.TrimRight(res, "\n")
	if res != "" {
		res += "\n"
	}
	return res
}

func writeAtomicText(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".hc-mcp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err == nil {
		_, err = f.WriteString(content)
	}
	if err == nil {
		err = f.Close()
	} else {
		_ = f.Close()
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
