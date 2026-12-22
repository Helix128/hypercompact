package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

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
	case "opencode":
		if scope == "project" {
			return filepath.Join(projectDir, ".opencode", "plugins", "hypercompact.js"), nil
		}
		return filepath.Join(opencodeUserDir(home), "plugins", "hypercompact.js"), nil
	default:
		return "", fmt.Errorf("unknown agent %q", agent)
	}
}

// resolveTarget follows a symlinked config so the link itself is preserved;
// a dangling link is refused rather than replaced.
func resolveTarget(path string) (string, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		return path, nil
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("refusing to replace symlinked config %s: %w", path, err)
	}
	return target, nil
}

// writeAtomicBytes writes b to a temp file in the target directory, fsyncs it and
// renames it over path, preserving the existing mode (default 0600) and symlinks.
func writeAtomicBytes(path string, b []byte) error {
	path, err := resolveTarget(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	mode := os.FileMode(0600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".hc-tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// errNoChange lets a mutation skip the write.
var errNoChange = errors.New("no change")

func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// lineEnding is CRLF for text that uses it throughout, LF otherwise.
func lineEnding(s string) string {
	if n := strings.Count(s, "\r\n"); n > 0 && n == strings.Count(s, "\n") {
		return "\r\n"
	}
	return "\n"
}

func writeAtomicJSON(path string, v any) error {
	b, err := marshalJSON(v)
	if err != nil {
		return err
	}
	return writeAtomicBytes(path, b)
}

func parseJSONMap(path string, b []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func readJSONMap(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{}, nil
		}
		return nil, err
	}
	return parseJSONMap(path, b)
}

// modifyJSON is a read-modify-write of a JSON config. If the file changed on disk
// between read and write (e.g. the agent rewrote it) the mutation is re-applied.
// ponytail: a small window between the final compare and rename remains; flock
// would not help because the agents do not take it.
func modifyJSON(path string, mutate func(m map[string]any) error) error {
	for attempt := 0; ; attempt++ {
		orig, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		m, err := parseJSONMap(path, orig)
		if err != nil {
			return err
		}
		if err := mutate(m); err != nil {
			if errors.Is(err, errNoChange) {
				return nil
			}
			return err
		}
		out, err := marshalJSON(m)
		if err != nil {
			return err
		}
		out = bytes.ReplaceAll(out, []byte("\n"), []byte(lineEnding(string(orig))))
		cur, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if bytes.Equal(cur, orig) {
			return writeAtomicBytes(path, out)
		}
		if attempt >= 3 {
			return fmt.Errorf("%s keeps changing; giving up", path)
		}
	}
}

// isHypercompactCmd matches only commands whose executable is hypercomp (or the
// legacy hc-hooks) followed by `<marker>` and an optional `--mode <mode>`.
func isHypercompactCmd(cmd, marker string) bool {
	re := regexp.MustCompile(`(^|[\\/'"])(hypercomp|hc-hooks)(?i:\.exe)?['"]? ` + regexp.QuoteMeta(marker) + `( --mode (observe|compact))?$`)
	return re.MatchString(strings.TrimSpace(cmd))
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

// Install registers official hooks for claude, codex, agy, or opencode without overwriting user hooks.
func Install(agent, scope, projectDir, mode, selfBin string) (string, error) {
	if !policy.ValidMode(mode) {
		return "", errors.New("mode must be observe or compact")
	}
	path, err := configPath(agent, scope, projectDir)
	if err != nil {
		return "", err
	}
	if agent == "agy" {
		_, statErr := os.Stat(path)
		freshDir := errors.Is(statErr, os.ErrNotExist)
		if err := os.MkdirAll(path, 0755); err != nil {
			return "", err
		}
		if err := installAgy(path, scope, projectDir, mode, selfBin); err != nil {
			if freshDir { // only remove a plugin dir we just created
				err = errors.Join(err, os.RemoveAll(path))
			}
			return "", err
		}
		return path, nil
	}
	if agent == "opencode" {
		if b, err := os.ReadFile(path); err == nil && !bytes.Contains(b, []byte(opencodeMarker)) {
			return "", fmt.Errorf("%s was not written by Hypercompact; move it before installing", path)
		}
		return path, writeAtomicBytes(path, opencodePlugin(selfBin, mode))
	}
	return installClaudeCodex(agent, scope, projectDir, mode, selfBin, path)
}

func installAgy(path, scope, projectDir, mode, selfBin string) error {
	manifest := map[string]any{
		"name":        "hypercompact",
		"version":     "0.1.0",
		"description": "Reversible local compaction and lifecycle hooks for eligible build, test, and tool output.",
	}
	if err := writeAtomicJSON(filepath.Join(path, "plugin.json"), manifest); err != nil {
		return err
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
		return err
	}
	agent := "agy"
	if err := installMCP(agent, scope, projectDir, selfBin); err != nil {
		return err
	}
	return nil
}

// HookEntry builds the executable command for installed and temporary hooks.
func HookEntry(selfBin, agent, mode string) map[string]any {
	entry := map[string]any{"type": "command"}
	bin := policy.ShellQuote(selfBin)
	if runtime.GOOS == "windows" && filepath.IsAbs(selfBin) {
		bin = "& " + policy.ShellQuotePowerShell(selfBin)
		if agent == "claude" {
			entry["shell"] = "powershell"
		}
	}
	entry["command"] = fmt.Sprintf("%s handle %s --mode %s", bin, agent, mode)
	return entry
}

func installClaudeCodex(agent, scope, projectDir, mode, selfBin, path string) (string, error) {

	prev, prevErr := os.ReadFile(path)
	marker := "handle " + agent
	entry := HookEntry(selfBin, agent, mode)
	err := modifyJSON(path, func(rootDoc map[string]any) error {
		hooksMap, ok := rootDoc["hooks"].(map[string]any)
		if !ok || hooksMap == nil {
			hooksMap = map[string]any{}
		}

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
			addGroup("PostToolUse", map[string]any{"matcher": "Bash|Grep|Glob|mcp__.*", "hooks": []any{entry}})
			addGroup("PostToolUseFailure", map[string]any{"hooks": []any{entry}})
		} else {
			addGroup("PreToolUse", map[string]any{"matcher": "Bash", "hooks": []any{entry}})
			addGroup("SubagentStart", map[string]any{"hooks": []any{entry}})
		}
		addGroup("PreCompact", map[string]any{"hooks": []any{entry}})
		addGroup("PostCompact", map[string]any{"hooks": []any{entry}})

		rootDoc["hooks"] = hooksMap
		return nil
	})
	if err != nil {
		return "", err
	}
	if err := installMCP(agent, scope, projectDir, selfBin); err != nil {
		// Roll back the hooks so a failed install is not left half-applied.
		if prevErr == nil {
			err = errors.Join(err, writeAtomicBytes(path, prev))
		} else if errors.Is(prevErr, os.ErrNotExist) {
			if target, rerr := resolveTarget(path); rerr == nil {
				err = errors.Join(err, os.Remove(target))
			}
		}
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
		// Remove only files we own, then the directory if nothing else is left.
		for _, f := range []string{"plugin.json", "hooks.json", "mcp_config.json"} {
			if err := os.Remove(filepath.Join(path, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
		}
		_ = os.Remove(path) // fails (kept) when user files remain
		return path, nil
	}
	if agent == "opencode" {
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return path, nil
		}
		if err != nil {
			return "", err
		}
		if !bytes.Contains(b, []byte(opencodeMarker)) {
			return "", fmt.Errorf("%s was not written by Hypercompact; move it somewhere else and run uninstall again", path)
		}
		return path, os.Remove(path)
	}
	if err := uninstallMCP(agent, scope, projectDir); err != nil {
		return "", err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	marker := "handle " + agent
	return path, modifyJSON(path, func(rootDoc map[string]any) error {
		hooksMap, ok := rootDoc["hooks"].(map[string]any)
		if !ok || hooksMap == nil {
			return nil
		}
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
		return nil
	})
}

// InspectStatus checks binary availability and hook installation for every agent.
func InspectStatus(scope, projectDir string) ([]AgentStatus, error) {
	var out []AgentStatus
	for _, agent := range policy.Agents {
		cfgPath, err := configPath(agent, scope, projectDir)
		if err != nil {
			return nil, err
		}
		st := AgentStatus{
			Agent:      agent,
			ConfigPath: cfgPath,
		}
		if _, err := exec.LookPath(agent); err == nil {
			st.BinaryFound = true
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			b, err := exec.CommandContext(ctx, agent, "--version").Output()
			cancel()
			if err == nil {
				st.Version = strings.TrimSpace(strings.Split(string(b), "\n")[0])
			}
		}
		if agent == "agy" {
			st.HookSurface = "SessionStart, PreToolUse (run_command overwrite), PostInvocation"
			if b, err := os.ReadFile(filepath.Join(cfgPath, "hooks.json")); err == nil && (strings.Contains(string(b), "hypercomp") || strings.Contains(string(b), "hc-hooks")) {
				st.Installed = true
				if strings.Contains(string(b), "--mode observe") {
					st.Mode = "observe"
				} else {
					st.Mode = "compact"
				}
			}
		} else if agent == "opencode" {
			if b, err := os.ReadFile(cfgPath); err == nil && bytes.Contains(b, []byte(opencodeMarker)) {
				st.Installed = true
				st.HookSurface = "tool execute.after, session context, session compaction"
				st.Mode = "compact"
				if bytes.Contains(b, []byte(`const MODE = "observe"`)) {
					st.Mode = "observe"
				}
			}
		} else if rootDoc, err := readJSONMap(cfgPath); err == nil {
			if hooksMap, ok := rootDoc["hooks"].(map[string]any); ok {
				primary := "PostToolUse"
				if agent == "codex" {
					primary = "PreToolUse"
				}
				var installed []string
				for _, event := range slices.Sorted(maps.Keys(hooksMap)) {
					groups, _ := hooksMap[event].([]any)
					if found, mode := findInstalledMode(groups, "handle "+agent); found {
						installed = append(installed, event)
						if !st.Installed || event == primary {
							st.Installed, st.Mode = true, mode
						}
					}
				}
				st.HookSurface = strings.Join(installed, ", ")
			}
		}
		st.MCPInstalled = isMCPInstalled(agent, scope, projectDir)
		out = append(out, st)
	}
	return out, nil
}
