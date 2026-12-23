package installer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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
	// DisabledIn is the settings file that turns the Claude Code plugin off.
	DisabledIn string `json:"disabled_in,omitempty"`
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
func writeAtomicBytes(path string, b []byte) (err error) {
	path, err = resolveTarget(path)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("cannot write %s: %w", path, err)
		}
	}()
	mode := os.FileMode(0600)
	prev, existed, err := readFile(path)
	if err != nil {
		return err
	}
	if existed {
		if fi, err := os.Stat(path); err == nil {
			mode = fi.Mode().Perm()
		}
	}
	var missing []string
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) || dir == filepath.Dir(dir) {
			break
		}
		missing = append(missing, dir)
	}
	// Undone last to first: the file, then the deepest folder, then its parents.
	for _, dir := range slices.Backward(missing) {
		onUndo(func() error { _ = os.Remove(dir); return nil }) // only when empty
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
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
	if err := rename(tmp, path); err != nil {
		return err
	}
	onUndo(func() error { return restore(path, true, b, prev, existed, mode) })
	return nil
}

// removeFile deletes a file in a way a failed install can take back.
func removeFile(path string) error {
	prev, existed, err := readFile(path)
	if err != nil || !existed {
		return err
	}
	mode := os.FileMode(0600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := removePath(path); err != nil {
		return err
	}
	onUndo(func() error { return restore(path, false, nil, prev, true, mode) })
	return nil
}

// restore puts a file back, unless someone else has changed it since we did.
// present is false when we removed it; written may be empty.
func restore(path string, present bool, written, prev []byte, existed bool, mode os.FileMode) error {
	now, there, err := readFile(path)
	if err != nil {
		return err
	}
	if there != present || !bytes.Equal(now, written) {
		return fmt.Errorf("%s was changed by another program and was not put back", path)
	}
	if !existed {
		return os.Remove(path)
	}
	if err := writeAtomicBytes(path, prev); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

// The two steps that change a file, replaced by tests to fail them.
var rename, removePath = os.Rename, os.Remove

// journal holds the way back from every step of the install that is running.
var journal *[]func() error

func onUndo(f func() error) {
	if journal != nil {
		*journal = append(*journal, f)
	}
}

// atomically runs fn and takes back its file changes if it fails, so the setup
// that worked before still works. Undoing stops at the first file that cannot
// be put back: the earlier steps stay, and with them the form they wrote.
func atomically(fn func() error) error {
	var steps []func() error
	journal = &steps
	defer func() { journal = nil }()
	err := fn()
	journal = nil
	if err != nil {
		for _, undo := range slices.Backward(steps) {
			if failed := undo(); failed != nil {
				return errors.Join(err, failed)
			}
		}
	}
	return err
}

// lineEnding is CRLF for text that uses it throughout, LF otherwise.
func lineEnding(s string) string {
	if n := strings.Count(s, "\r\n"); n > 0 && n == strings.Count(s, "\n") {
		return "\r\n"
	}
	return "\n"
}

func writeAtomicJSON(path string, v any) error {
	b, err := encodeJSON(v)
	if err != nil {
		return err
	}
	return writeAtomicBytes(path, b)
}

func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return buf.Bytes(), err
}

// programName is what releases call the program. Hooks and the server share it,
// so another program is never taken for ours.
const programName = `(hypercomp|hc-hooks)(?i:\.exe)?`

var programPath = regexp.MustCompile(`(^|[\\/])` + programName + `$`)

// isHypercompactCmd matches only commands whose executable is hypercomp (or the
// legacy hc-hooks) followed by `<marker>` and an optional `--mode <mode>`.
func isHypercompactCmd(cmd, marker string) bool {
	re := regexp.MustCompile(`(^|[\\/'"])` + programName + `['"]? ` + regexp.QuoteMeta(marker) + `( --mode (observe|compact))?$`)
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
// Claude Code gets a plugin folder of its own when it lists it; inSettings asks
// for entries in its settings files instead.
func Install(agent, scope, projectDir, mode, selfBin string, inSettings ...bool) (path string, err error) {
	err = atomically(func() error {
		path, err = installAgent(agent, scope, projectDir, mode, selfBin, slices.Contains(inSettings, true))
		return err
	})
	if err != nil {
		return "", err
	}
	return path, nil
}

func installAgent(agent, scope, projectDir, mode, selfBin string, inSettings bool) (string, error) {
	if !policy.ValidMode(mode) {
		return "", errors.New("mode must be observe or compact")
	}
	path, err := configPath(agent, scope, projectDir)
	if err != nil {
		return "", err
	}
	if agent == "agy" {
		if err := installAgy(path, scope, projectDir, mode, selfBin); err != nil {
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
	if agent == "claude" && scope == "user" {
		return installClaudeUser(mode, selfBin, path, inSettings)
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

// hookGroups lists the hook groups installed for claude or codex, by event.
func hookGroups(agent, mode, selfBin string) map[string]any {
	entry := HookEntry(selfBin, agent, mode)
	group := func(matcher string) []any {
		g := map[string]any{"hooks": []any{entry}}
		if matcher != "" {
			g["matcher"] = matcher
		}
		return []any{g}
	}
	groups := map[string]any{
		"SessionStart": group(""),
		"PreToolUse":   group("Bash"),
		"PreCompact":   group(""),
		"PostCompact":  group(""),
	}
	if agent == "claude" {
		groups["PostToolUse"] = group("Bash|Grep|Glob|mcp__.*")
		groups["PostToolUseFailure"] = group("")
	} else {
		groups["SubagentStart"] = group("")
	}
	return groups
}

var hookEvents = []string{"SessionStart", "SubagentStart", "PreToolUse", "PostToolUse", "PostToolUseFailure", "PreCompact", "PostCompact"}

// hasGroups reports whether the release hooks in m are exactly the wanted ones.
func hasGroups(m map[string]any, marker string, want map[string]any) bool {
	hooks, _ := m["hooks"].(map[string]any)
	found := 0
	for ev, v := range hooks {
		groups, _ := v.([]any)
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			list, _ := gm["hooks"].([]any)
			for _, h := range list {
				if !releaseEntry(marker, ev, gm, h) {
					continue
				}
				wanted, _ := want[ev].([]any)
				if len(wanted) == 0 {
					return false
				}
				w := wanted[0].(map[string]any)
				a, _ := json.Marshal([]any{gm["matcher"], h})
				b, _ := json.Marshal([]any{w["matcher"], w["hooks"].([]any)[0]})
				if string(a) != string(b) {
					return false
				}
				found++
			}
		}
	}
	return found == len(want)
}

func insertHooks(path, marker string, all map[string]any) error {
	// Every group runs the same command.
	added := all["SessionStart"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"].(string)
	return insertJSON(path, marker, added, func(b []byte, doc *node, m map[string]any) ([]byte, error) {
		// An event where the user edited our hook keeps theirs and gets no second one.
		want := maps.Clone(all)
		for _, ev := range editedEvents(m, marker) {
			delete(want, ev)
		}
		if hasGroups(m, marker, want) {
			return b, nil
		}
		if err := shape(m); err != nil {
			return nil, err
		}
		b, emptied, err := removeHandlers(b, marker)
		if err != nil {
			return nil, err
		}
		for _, ev := range hookEvents {
			groups, ok := want[ev].([]any)
			if !ok {
				continue
			}
			if doc, err = parseDoc(b); err != nil {
				return nil, err
			}
			hooks := doc.lookup("hooks")
			if hooks == nil {
				b = appendItem(b, nil, doc, "hooks", want)
				break
			}
			if hooks.member(ev) < 0 {
				b = appendItem(b, doc, hooks, ev, groups)
			} else {
				b = appendItem(b, hooks, hooks.lookup(ev), "", groups[0])
			}
		}
		for _, ev := range emptied {
			if want[ev] == nil {
				b = prune(b, record{}, "hooks", ev)
			}
		}
		return b, nil
	})
}

func installClaudeCodex(agent, scope, projectDir, mode, selfBin, path string) (string, error) {
	// Every file is checked before the first one is changed.
	mcp, err := mcpConfigPath(agent, scope, projectDir)
	if err != nil {
		return "", err
	}
	if err := errors.Join(editable(path), editable(mcp)); err != nil {
		return "", err
	}
	if err := insertHooks(path, "handle "+agent, hookGroups(agent, mode, selfBin)); err != nil {
		return "", err
	}
	if err := installMCP(agent, scope, projectDir, selfBin); err != nil {
		return "", err
	}
	return path, nil
}

// editable reports why a shared file could not take our entries.
func editable(path string) error {
	target, err := resolveTarget(path)
	if err != nil {
		return err
	}
	b, existed, err := readFile(target)
	if err != nil || !existed {
		return err
	}
	if filepath.Ext(path) == ".toml" {
		_, err = decodeTOML(b)
	} else {
		var m map[string]any
		if m, err = decodeJSON(b); err == nil {
			err = shape(m)
		}
	}
	if err != nil {
		return fmt.Errorf("%s was left alone: %w", path, err)
	}
	return nil
}

// shape refuses containers of our entries that hold something else.
func shape(m map[string]any) error {
	if v, ok := m["mcpServers"]; ok {
		if _, ok := v.(map[string]any); !ok {
			return errors.New(`"mcpServers" is not an object`)
		}
	}
	v, ok := m["hooks"]
	hooks, isMap := v.(map[string]any)
	if ok && !isMap {
		return errors.New(`"hooks" is not an object`)
	}
	for _, ev := range hookEvents {
		if v, ok := hooks[ev]; ok {
			if _, ok := v.([]any); !ok {
				return fmt.Errorf("hooks.%s is not a list", ev)
			}
		}
	}
	return nil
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
	// Every place is cleaned even if another one cannot be.
	err = uninstallMCP(agent, scope, projectDir)
	if agent == "claude" && scope == "user" {
		err = errors.Join(err, removeClaudePlugin())
	}
	return path, errors.Join(err, cleanJSON(path, "handle "+agent))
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
		st.Version, st.BinaryFound = binaryVersion(agent)
		if err := inspectSetup(&st, scope, projectDir); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

// inspectSetup fills in what is installed for st.Agent.
func inspectSetup(st *AgentStatus, scope, projectDir string) error {
	agent := st.Agent
	// The plugin folder wins over the settings file when it holds our hooks.
	hooksPath, plugin := st.ConfigPath, false
	if agent == "claude" && scope == "user" {
		dir, err := claudePluginDir()
		if err != nil {
			return err
		}
		if file := filepath.Join(dir, "hooks", "hooks.json"); holdsOurs(file, "handle claude") {
			if _, err := os.Stat(filepath.Join(dir, ".claude-plugin", "plugin.json")); err == nil {
				hooksPath, plugin, st.ConfigPath = file, true, dir
				st.DisabledIn = ClaudePluginDisabledIn()
			}
		}
	}
	if agent == "agy" {
		st.HookSurface = "SessionStart, PreToolUse (run_command overwrite), PostInvocation"
		if b, err := os.ReadFile(filepath.Join(st.ConfigPath, "hooks.json")); err == nil && (strings.Contains(string(b), "hypercomp") || strings.Contains(string(b), "hc-hooks")) {
			st.Installed = true
			if strings.Contains(string(b), "--mode observe") {
				st.Mode = "observe"
			} else {
				st.Mode = "compact"
			}
		}
	} else if agent == "opencode" {
		if b, err := os.ReadFile(st.ConfigPath); err == nil && bytes.Contains(b, []byte(opencodeMarker)) {
			st.Installed = true
			st.HookSurface = "tool execute.after, session context, session compaction"
			st.Mode = "compact"
			if bytes.Contains(b, []byte(`const MODE = "observe"`)) {
				st.Mode = "observe"
			}
		}
	} else if rootDoc, err := readJSONMap(hooksPath); err == nil {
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
	if plugin {
		st.MCPInstalled = hasJSONMCP(filepath.Join(st.ConfigPath, ".mcp.json"))
	}
	return nil
}

// InstalledMode is the mode of the current setup, so a new install keeps it.
func InstalledMode(agent, scope, projectDir string) string {
	path, err := configPath(agent, scope, projectDir)
	if err != nil {
		return "compact"
	}
	st := AgentStatus{Agent: agent, ConfigPath: path}
	if err := inspectSetup(&st, scope, projectDir); err != nil || st.Mode == "" {
		return "compact"
	}
	return st.Mode
}
