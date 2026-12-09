package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"hypercompact/internal/domain/policy"
)

type AgentStatus struct {
	Agent        string `json:"agent"`
	BinaryFound  bool   `json:"binary_found"`
	Version      string `json:"version,omitempty"`
	HookSurface  string `json:"hook_surface"`
	ConfigPath   string `json:"config_path"`
	Installed    bool   `json:"installed"`
	MCPInstalled bool   `json:"mcp_installed"`
	Mode         string `json:"mode,omitempty"`
}

func configPath(agent, scope, projectDir string) (string, error) {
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
			return filepath.Join(projectDir, ".claude", "settings.json"), nil
		}
		if cfg := os.Getenv("CLAUDE_CONFIG_DIR"); cfg != "" {
			return filepath.Join(cfg, "settings.json"), nil
		}
		return filepath.Join(home, ".claude", "settings.json"), nil
	case "codex":
		if scope == "project" {
			return filepath.Join(projectDir, ".codex", "hooks.json"), nil
		}
		if cfg := os.Getenv("CODEX_HOME"); cfg != "" {
			return filepath.Join(cfg, "hooks.json"), nil
		}
		return filepath.Join(home, ".codex", "hooks.json"), nil
	case "agy":
		if scope == "project" {
			return filepath.Join(projectDir, ".agents", "plugins", "hypercompact"), nil
		}
		return filepath.Join(home, ".gemini", "config", "plugins", "hypercompact"), nil
	default:
		return "", fmt.Errorf("unknown agent %q", agent)
	}
}

func writeAtomicJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	f, err := os.CreateTemp(filepath.Dir(path), ".hc-hooks-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err == nil {
		_, err = f.Write(b)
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

func readJSONMap(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{}, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func isHypercompactCmd(cmd, marker string) bool {
	return (strings.Contains(cmd, "hypercomp") || strings.Contains(cmd, "hc-hooks")) && strings.Contains(cmd, marker)
}

func stripHookGroups(groups []any, marker string) []any {
	var kept []any
	for _, g := range groups {
		gm, ok := g.(map[string]any)
		if !ok {
			kept = append(kept, g)
			continue
		}
		handlers, ok := gm["hooks"].([]any)
		if !ok {
			kept = append(kept, g)
			continue
		}
		var rem []any
		for _, h := range handlers {
			hm, ok := h.(map[string]any)
			if ok {
				if cmd, ok := hm["command"].(string); ok && isHypercompactCmd(cmd, marker) {
					continue
				}
			}
			rem = append(rem, h)
		}
		if len(rem) > 0 {
			gm["hooks"] = rem
			kept = append(kept, gm)
		}
	}
	return kept
}

func findInstalledMode(groups []any, marker string) (bool, string) {
	for _, g := range groups {
		gm, ok := g.(map[string]any)
		if !ok {
			continue
		}
		handlers, ok := gm["hooks"].([]any)
		if !ok {
			continue
		}
		for _, h := range handlers {
			hm, ok := h.(map[string]any)
			if !ok {
				continue
			}
			cmd, _ := hm["command"].(string)
			if !isHypercompactCmd(cmd, marker) {
				continue
			}
			if strings.Contains(cmd, "--mode observe") {
				return true, "observe"
			}
			return true, "compact"
		}
	}
	return false, ""
}

// Install registers official hooks for claude, codex, or agy without overwriting user hooks.
func Install(agent, scope, projectDir, mode, selfBin string) (string, error) {
	if !policy.ValidMode(mode) {
		return "", errors.New("mode must be observe or compact")
	}
	path, err := configPath(agent, scope, projectDir)
	if err != nil {
		return "", err
	}
	if agent == "agy" {
		if err := os.MkdirAll(path, 0755); err != nil {
			return "", err
		}
		manifest := map[string]any{
			"name":        "hypercompact",
			"version":     "0.1.0",
			"description": "Reversible local compaction and lifecycle hooks for eligible build, test, and tool output.",
		}
		if err := writeAtomicJSON(filepath.Join(path, "plugin.json"), manifest); err != nil {
			return "", err
		}
		cmd := fmt.Sprintf("%s handle agy --mode %s", policy.ShellQuote(selfBin), mode)
		handler := map[string]any{
			"type":    "command",
			"command": cmd,
			"timeout": 10,
		}
		hooksDoc := map[string]any{
			"hypercompact": map[string]any{
				"SessionStart": []any{handler},
				"PreToolUse": []any{
					map[string]any{
						"matcher": "run_command",
						"hooks":   []any{handler},
					},
				},
				"PostInvocation": []any{handler},
			},
		}
		if err := writeAtomicJSON(filepath.Join(path, "hooks.json"), hooksDoc); err != nil {
			return "", err
		}
		if err := installMCP(agent, scope, projectDir, selfBin); err != nil {
			return "", err
		}
		return path, nil
	}

	rootDoc, err := readJSONMap(path)
	if err != nil {
		return "", err
	}
	hooksMap, ok := rootDoc["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = map[string]any{}
	}

	marker := "handle " + agent
	cmd := fmt.Sprintf("%s handle %s --mode %s", policy.ShellQuote(selfBin), agent, mode)
	entry := map[string]any{"type": "command", "command": cmd}

	for _, ev := range []string{"SessionStart", "SubagentStart", "PreToolUse", "PostToolUse", "PostToolUseFailure", "PreCompact", "PostCompact"} {
		if existing, ok := hooksMap[ev].([]any); ok {
			cleaned := stripHookGroups(existing, marker)
			if len(cleaned) == 0 {
				delete(hooksMap, ev)
			} else {
				hooksMap[ev] = cleaned
			}
		}
	}

	addGroup := func(ev string, group map[string]any) {
		existing, _ := hooksMap[ev].([]any)
		hooksMap[ev] = append(existing, group)
	}
	addGroup("SessionStart", map[string]any{"hooks": []any{entry}})
	if agent == "claude" {
		addGroup("PreToolUse", map[string]any{"matcher": "Bash", "hooks": []any{entry}})
		addGroup("PostToolUse", map[string]any{"matcher": "Bash|Grep|Glob|WebFetch|WebSearch|mcp__.*", "hooks": []any{entry}})
		addGroup("PostToolUseFailure", map[string]any{"hooks": []any{entry}})
	} else {
		addGroup("PreToolUse", map[string]any{"matcher": "Bash", "hooks": []any{entry}})
		addGroup("SubagentStart", map[string]any{"hooks": []any{entry}})
	}
	addGroup("PreCompact", map[string]any{"hooks": []any{entry}})
	addGroup("PostCompact", map[string]any{"hooks": []any{entry}})

	rootDoc["hooks"] = hooksMap
	if err := writeAtomicJSON(path, rootDoc); err != nil {
		return "", err
	}
	if err := installMCP(agent, scope, projectDir, selfBin); err != nil {
		return "", err
	}
	return path, nil
}

// Uninstall removes only Hypercompact's hook entries/plugin for the target agent.
func Uninstall(agent, scope, projectDir string) (string, error) {
	path, err := configPath(agent, scope, projectDir)
	if err != nil {
		return "", err
	}
	if agent == "agy" {
		if err := uninstallMCP(agent, scope, projectDir); err != nil {
			return "", err
		}
		manifest := filepath.Join(path, "plugin.json")
		if _, err := os.Stat(manifest); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return path, nil
			}
			return "", err
		}
		return path, os.RemoveAll(path)
	}
	if err := uninstallMCP(agent, scope, projectDir); err != nil {
		return "", err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	rootDoc, err := readJSONMap(path)
	if err != nil {
		return "", err
	}
	hooksMap, ok := rootDoc["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		return path, nil
	}
	marker := "handle " + agent
	for _, ev := range []string{"SessionStart", "SubagentStart", "PreToolUse", "PostToolUse", "PostToolUseFailure", "PreCompact", "PostCompact"} {
		if existing, ok := hooksMap[ev].([]any); ok {
			cleaned := stripHookGroups(existing, marker)
			if len(cleaned) == 0 {
				delete(hooksMap, ev)
			} else {
				hooksMap[ev] = cleaned
			}
		}
	}
	if len(hooksMap) == 0 {
		delete(rootDoc, "hooks")
	} else {
		rootDoc["hooks"] = hooksMap
	}
	return path, writeAtomicJSON(path, rootDoc)
}

// InspectStatus checks binary availability and hook installation for all 3 agents.
func InspectStatus(scope, projectDir string) ([]AgentStatus, error) {
	surfaces := map[string]string{
		"claude": "SessionStart, PreToolUse (Bash), PostToolUse (Bash|Grep|Glob|WebFetch|WebSearch|mcp__*), PostCompact",
		"codex":  "SessionStart, SubagentStart, PreToolUse (Bash updatedInput)",
		"agy":    "SessionStart, PreToolUse (run_command overwrite), PostInvocation",
	}
	var out []AgentStatus
	for _, agent := range []string{"claude", "codex", "agy"} {
		cfgPath, err := configPath(agent, scope, projectDir)
		if err != nil {
			return nil, err
		}
		st := AgentStatus{
			Agent:       agent,
			HookSurface: surfaces[agent],
			ConfigPath:  cfgPath,
		}
		if _, err := exec.LookPath(agent); err == nil {
			st.BinaryFound = true
			if b, err := exec.Command(agent, "--version").Output(); err == nil {
				st.Version = strings.TrimSpace(strings.Split(string(b), "\n")[0])
			}
		}
		if agent == "agy" {
			if b, err := os.ReadFile(filepath.Join(cfgPath, "hooks.json")); err == nil && (strings.Contains(string(b), "hypercomp") || strings.Contains(string(b), "hc-hooks")) {
				st.Installed = true
				if strings.Contains(string(b), "--mode observe") {
					st.Mode = "observe"
				} else {
					st.Mode = "compact"
				}
			}
		} else if rootDoc, err := readJSONMap(cfgPath); err == nil {
			if hooksMap, ok := rootDoc["hooks"].(map[string]any); ok {
				ev := "PostToolUse"
				if agent == "codex" {
					ev = "PreToolUse"
				}
				if groups, ok := hooksMap[ev].([]any); ok {
					st.Installed, st.Mode = findInstalledMode(groups, "handle "+agent)
				}
			}
		}
		st.MCPInstalled = isMCPInstalled(agent, scope, projectDir)
		out = append(out, st)
	}
	return out, nil
}
