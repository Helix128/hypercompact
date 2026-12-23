package installer

// Claude Code loads a folder under skills/ that has a plugin manifest at the
// start of each session, so a user install there needs no settings entry.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"hypercompact/internal/domain/policy"
	"hypercompact/skills"
)

// LookPath finds a client program. Tests replace it so none is ever started.
var LookPath = exec.LookPath

const (
	pluginID = "hypercompact@skills-dir"
	// The plugin's server gets a longer tool prefix than a configured one.
	oldToolPrefix = "mcp__hypercompact-skills"
	newToolPrefix = "mcp__plugin_hypercompact_hypercompact-skills"
)

func binaryVersion(name string) (version string, found bool) {
	path, err := LookPath(name)
	if err != nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return "", true
	}
	return strings.TrimSpace(strings.Split(string(b), "\n")[0]), true
}

var errNoClaude = errors.New("claude cannot be run")

// ListPlugins asks Claude Code which plugins it loads. A claude too old to
// answer lists nothing. Tests replace it.
var ListPlugins = func() ([]byte, error) {
	path, err := LookPath("claude")
	if err != nil {
		return nil, errNoClaude
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "plugin", "list", "--json")
	// From the home folder, so no project's settings decide a user install.
	cmd.Dir, _ = os.UserHomeDir()
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, errNoClaude
	case errors.As(err, &exit):
		return nil, nil
	case err != nil:
		return nil, errNoClaude
	}
	return out, nil
}

// lists reports whether some object in the JSON is named after our plugin.
func lists(v any) bool {
	switch v := v.(type) {
	case []any:
		return slices.ContainsFunc(v, lists)
	case map[string]any:
		if v["id"] == pluginID || v["name"] == pluginID {
			return true
		}
		for _, child := range v {
			if lists(child) {
				return true
			}
		}
	}
	return false
}

func claudeDir() (string, error) {
	settings, err := configPath("claude", "user", ".")
	return filepath.Dir(settings), err
}

func claudePluginDir() (string, error) {
	dir, err := claudeDir()
	return filepath.Join(dir, "skills", "hypercompact"), err
}

// ClaudePluginDisabledIn names a settings file of the user that turns the
// plugin off.
func ClaudePluginDisabledIn() string {
	dir, err := claudeDir()
	if err != nil {
		return ""
	}
	for _, name := range []string{"settings.json", "settings.local.json"} {
		file := filepath.Join(dir, name)
		m, err := readJSONMap(file)
		if err != nil {
			continue
		}
		if enabled, ok := m["enabledPlugins"].(map[string]any); ok && enabled[pluginID] == false {
			return file
		}
	}
	return ""
}

func holdsOurs(path, marker string) bool {
	b, err := os.ReadFile(path)
	return err == nil && hasOurJSON(marker)(b)
}

var pluginManifest = map[string]any{
	"name":        "hypercompact",
	"version":     "0.1.0",
	"description": "Reversible local compaction and lifecycle hooks for eligible build, test, and tool output.",
}

// pluginFiles are what the folder holds, in the order of removal: without its
// manifest, which comes first, Claude Code loads nothing.
var pluginFiles = []struct {
	name    string
	written func(m map[string]any) bool // as a release wrote it
}{
	{filepath.Join(".claude-plugin", "plugin.json"), func(m map[string]any) bool { return reflect.DeepEqual(m, pluginManifest) }},
	{filepath.Join("hooks", "hooks.json"), func(m map[string]any) bool {
		_, ok := m["hooks"].(map[string]any)
		// withoutOurs empties m, so the check for edits comes first.
		return ok && len(m) == 1 && len(editedEvents(m, "handle claude")) == 0 && len(withoutOurs(m, "handle claude")) == 0
	}},
	{".mcp.json", func(m map[string]any) bool {
		return len(m) == 1 && !editedServer(m) && len(withoutOurs(m, noHooks)) == 0
	}},
}

// editedPluginFiles lists the files in the folder that are not as we wrote them.
// One that cannot be read is an error, not an edit.
func editedPluginFiles(dir string) ([]string, error) {
	var edited []string
	for _, f := range pluginFiles {
		path := filepath.Join(dir, f.name)
		b, existed, err := readFile(path)
		if err != nil {
			return nil, err
		}
		if !existed {
			continue
		}
		if m, err := decodeJSON(b); err != nil || !f.written(m) {
			edited = append(edited, path)
		}
	}
	return edited, nil
}

// ownFolder reports whether the plugin folder is missing or one we wrote.
func ownFolder(dir string) (bool, error) {
	// A link on the way here is judged by closedSkills, before this.
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil || !info.IsDir() {
		return false, err
	}
	if edited, err := editedPluginFiles(dir); err != nil || len(edited) > 0 {
		return false, err
	}
	if _, err := os.Stat(filepath.Join(dir, pluginFiles[0].name)); err == nil {
		return true, nil
	}
	// Without a manifest, only the skill that --skill writes may be here.
	b, existed, err := readFile(filepath.Join(dir, "SKILL.md"))
	return err == nil && (!existed || ourSkill(b)), err
}

// noFile reports that nothing can be at a path: it is missing, or runs through a
// file or a link that leads back to itself.
func noFile(err error) bool {
	// What Windows answers for a link that leads to itself; Go has no name for it.
	const cannotResolve = syscall.Errno(1921)
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) ||
		runtime.GOOS == "windows" && errors.Is(err, cannotResolve)
}

// hasPlugin reports whether dir holds a plugin, the only thing there that Claude
// Code registers. A manifest that cannot be looked at is an error.
func hasPlugin(dir string) (bool, error) {
	_, err := os.Stat(filepath.Join(dir, pluginFiles[0].name))
	switch {
	case err == nil:
		return true, nil
	case noFile(err):
		return false, nil
	case errors.Is(err, os.ErrPermission):
		at := dir
		if _, err := os.Lstat(at); err != nil {
			at = filepath.Dir(at)
		}
		return false, fmt.Errorf("%s cannot be read (%w), so it may hold a plugin; make it readable and run this again", at, errors.Unwrap(err))
	}
	return false, err
}

// closedSkills says why nothing may be made in the skills folder, or "". A link,
// which may be a Windows junction, leads to files that are not only Claude
// Code's, so nothing behind it is changed.
func closedSkills() (why string, linked bool) {
	claude, err := claudeDir()
	if err != nil {
		return "", false
	}
	skillsDir := filepath.Join(claude, "skills")
	// Every level on the way to what an install writes.
	plugin := filepath.Join(skillsDir, "hypercompact")
	levels := []string{claude, skillsDir, plugin, filepath.Join(plugin, ".claude-plugin"), filepath.Join(plugin, "hooks")}
	for _, f := range pluginFiles {
		levels = append(levels, filepath.Join(plugin, f.name))
	}
	for _, path := range levels {
		if _, err := os.Readlink(path); err == nil {
			return path + " is a link", true
		}
	}
	// The folder is made in the deepest one that exists.
	for _, dir := range []string{skillsDir, claude} {
		if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
			continue
		}
		f, err := os.CreateTemp(dir, ".hc-tmp-")
		if err != nil {
			return fmt.Sprintf("%s cannot be written to (%v)", dir, errors.Unwrap(err)), false
		}
		_ = f.Close()
		_ = os.Remove(f.Name())
		break
	}
	return "", false
}

// InstallNote says why an install used the settings files without being asked.
func InstallNote(agent, scope string, inSettings bool) string {
	if agent != "claude" || scope != "user" || inSettings {
		return ""
	}
	why, _ := closedSkills()
	dir, err := claudePluginDir()
	if why == "" || err != nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, pluginFiles[0].name)); err == nil {
		return ""
	}
	return "no plugin folder because " + why + "; added the entries to the settings files instead"
}

// ourSkill recognises the SKILL.md of this and earlier releases.
func ourSkill(b []byte) bool {
	return bytes.Equal(b, skills.HypercompactSkillMD) || bytes.Contains(b, []byte("description: Reduce reply and coding-session tokens"))
}

// pluginDocs are the contents of pluginFiles, in the same order.
func pluginDocs(mode, selfBin string) []map[string]any {
	return []map[string]any{
		pluginManifest,
		{"hooks": hookGroups("claude", mode, selfBin)},
		{"mcpServers": map[string]any{skillsMCPName: mcpServer(selfBin)}},
	}
}

func writeClaudePlugin(dir, mode, selfBin string) error {
	docs := pluginDocs(mode, selfBin)
	// The manifest goes last: until then there is no plugin.
	for i := len(pluginFiles) - 1; i >= 0; i-- {
		if err := writeAtomicJSON(filepath.Join(dir, pluginFiles[i].name), docs[i]); err != nil {
			return err
		}
	}
	return nil
}

// currentFolder reports whether an install would leave every file as it is.
func currentFolder(dir, mode, selfBin string) bool {
	for i, doc := range pluginDocs(mode, selfBin) {
		b, err := os.ReadFile(filepath.Join(dir, pluginFiles[i].name))
		want, werr := encodeJSON(doc)
		if err != nil || werr != nil || !bytes.Equal(b, want) {
			return false
		}
	}
	return true
}

// editedClaudeEntries reports entries of ours in the user's settings that were
// edited. They stay, and then there is no folder that would run them twice.
func editedClaudeEntries(settings string) (bool, error) {
	mcp, err := mcpConfigPath("claude", "user", ".")
	if err != nil {
		return false, err
	}
	// A file that cannot be parsed is reported by whoever has to change it.
	hooks, _ := readJSONMap(settings)
	servers, _ := readJSONMap(mcp)
	return len(editedEvents(hooks, "handle claude")) > 0 || editedServer(servers), nil
}

// installClaudeUser leaves one form: the plugin folder when Claude Code lists
// it, entries in the settings files otherwise. The form that works is removed
// only once the other one is in place.
func installClaudeUser(mode, selfBin, settings string, inSettings bool) (string, error) {
	dir, err := claudePluginDir()
	if err != nil {
		return "", err
	}
	why, linked := closedSkills()
	plugin := false
	if why != "" {
		if plugin, err = hasPlugin(dir); err != nil {
			return "", err
		}
	}
	// In a closed skills folder, one without a plugin is left alone.
	leave := why != "" && !plugin
	switch {
	case leave:
	case inSettings:
		if !plugin {
			break
		}
		// Only our own plugin can be taken out, and not through a link.
		own, err := ownFolder(dir)
		if err != nil {
			return "", err
		}
		if linked || !own {
			return "", fmt.Errorf("%s, so %s cannot be removed; remove it yourself and install again", why, dir)
		}
	case why != "":
		if _, err := ownFolder(dir); err != nil {
			return "", err
		}
		edited, err := editedClaudeEntries(settings)
		if err != nil {
			return "", err
		}
		if !edited && currentFolder(dir, mode, selfBin) {
			installed, err := tryClaudePlugin(dir, mode, selfBin, false)
			if err != nil || installed {
				return dir, err
			}
		}
		return "", fmt.Errorf("%s, so nothing there is changed, and %s cannot stay beside the settings entries as it is; move it away and install again", why, dir)
	default:
		own, err := ownFolder(dir)
		if err != nil {
			return "", err
		}
		if !own {
			return "", fmt.Errorf("%s was not written by Hypercompact, or was edited; it was left alone, move it before installing", dir)
		}
		edited, err := editedClaudeEntries(settings)
		if err != nil {
			return "", err
		}
		if !edited {
			installed, err := tryClaudePlugin(dir, mode, selfBin, true)
			if err != nil || installed {
				return dir, err
			}
		}
	}
	path, err := installClaudeCodex("claude", "user", ".", mode, selfBin, settings)
	if err != nil || leave {
		return path, err
	}
	return path, removeClaudePlugin()
}

// tryClaudePlugin writes the folder and, if Claude Code lists it, takes out
// what an earlier version inserted.
func tryClaudePlugin(dir, mode, selfBin string, write bool) (bool, error) {
	present := holdsOurs(filepath.Join(dir, "hooks", "hooks.json"), "handle claude")
	if _, err := LookPath("claude"); err != nil && !present {
		return false, nil
	}
	old, err := oldClaudeEntries()
	if err != nil {
		return false, err
	}
	for _, f := range old {
		if err := editable(f.path); err != nil {
			return false, err
		}
	}
	if write {
		if err := writeClaudePlugin(dir, mode, selfBin); err != nil {
			return false, err
		}
	}
	out, err := ListPlugins()
	var list any
	listed := err == nil && json.Unmarshal(out, &list) == nil && lists(list)
	// When claude cannot be run, the form already there is kept.
	if !listed && !(errors.Is(err, errNoClaude) && present) {
		return false, nil
	}
	for _, f := range old {
		if err := cleanJSON(f.path, f.marker); err != nil {
			return false, err
		}
	}
	return true, nil
}

type sharedEntry struct{ path, marker string }

// oldClaudeEntries lists the settings files that mention us. The others are not
// even parsed: a folder install has no business with them.
func oldClaudeEntries() ([]sharedEntry, error) {
	settings, err := configPath("claude", "user", ".")
	if err != nil {
		return nil, err
	}
	mcp, err := mcpConfigPath("claude", "user", ".")
	if err != nil {
		return nil, err
	}
	var old []sharedEntry
	for _, f := range []struct {
		entry sharedEntry
		sign  string
	}{{sharedEntry{settings, "handle claude"}, " handle claude"}, {sharedEntry{mcp, noHooks}, skillsMCPName}} {
		b, _, err := readFile(f.entry.path)
		if err != nil {
			return nil, err
		}
		if strings.Contains(string(b), f.sign) {
			old = append(old, f.entry)
		}
	}
	return old, nil
}

// removeClaudePlugin removes the files as we wrote them, the manifest first,
// then the folders left empty. A linked folder is not ours. A link on the way to
// it is not followed, so our plugin behind one is an error.
func removeClaudePlugin() error {
	dir, err := claudePluginDir()
	if err != nil {
		return err
	}
	if why, linked := closedSkills(); linked {
		if plugin, err := hasPlugin(dir); err != nil || !plugin {
			return err
		}
		if own, err := ownFolder(dir); err != nil || !own {
			return err
		}
		return fmt.Errorf("%s, so %s is not removed; remove it yourself and run uninstall again", why, dir)
	}
	// Says in full why a folder that cannot be read is left.
	if _, err := hasPlugin(dir); err != nil {
		return err
	}
	if info, err := os.Lstat(dir); noFile(err) || err == nil && !info.IsDir() {
		return nil
	} else if err != nil {
		return err
	}
	edited, err := editedPluginFiles(dir)
	if err != nil {
		return err
	}
	for _, f := range pluginFiles {
		path := filepath.Join(dir, f.name)
		if slices.Contains(edited, path) {
			continue
		}
		if err := removeFile(path); err != nil {
			return err
		}
	}
	for _, d := range []string{filepath.Join(dir, "hooks"), filepath.Join(dir, ".claude-plugin"), dir} {
		_ = os.Remove(d) // fails, keeping the folder, when anything is left in it
	}
	return nil
}

// Entry is a hook or server of ours that the user edited, which no install or
// uninstall touches.
type Entry struct {
	Name     string
	commands []string
}

// Starts reports whether one of the entry's commands runs program, which may be
// quoted the way a hook's shell reads it.
func (e Entry) Starts(program string) bool {
	native := func(s string) string {
		if runtime.GOOS == "windows" {
			return strings.ToLower(filepath.FromSlash(s))
		}
		return s
	}
	forms := []string{program, policy.ShellQuote(program), policy.ShellQuotePowerShell(program), `"` + program + `"`}
	for _, command := range e.commands {
		command = native(strings.TrimPrefix(command, "& "))
		for _, form := range forms {
			if form = native(form); command == form || strings.HasPrefix(command, form+" ") {
				return true
			}
		}
	}
	return false
}

// EditedEntries lists the edited hooks and server of an agent.
func EditedEntries(agent, scope, projectDir string) []Entry {
	var entries []Entry
	if agent == "agy" {
		dir, err := configPath(agent, scope, projectDir)
		if err != nil {
			return nil
		}
		entries = editedServerEntry(editedAgyHooks(dir), agent, filepath.Join(dir, "mcp_config.json"))
		if home, err := os.UserHomeDir(); err == nil && scope == "user" {
			entries = editedServerEntry(entries, agent, filepath.Join(home, ".gemini", "settings.json"))
		}
		return entries
	}
	settings, err := configPath(agent, scope, projectDir)
	if err != nil || agent != "claude" && agent != "codex" {
		return nil
	}
	hooks, _ := readJSONMap(settings)
	for _, ev := range editedEvents(hooks, "handle "+agent) {
		e := Entry{Name: fmt.Sprintf("the hook under hooks.%s in %s", ev, settings)}
		events, _ := hooks["hooks"].(map[string]any)
		groups, _ := events[ev].([]any)
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			list, _ := gm["hooks"].([]any)
			for _, h := range list {
				hm, _ := h.(map[string]any)
				command, _ := hm["command"].(string)
				e.commands = append(e.commands, command)
			}
		}
		entries = append(entries, e)
	}
	mcp, err := mcpConfigPath(agent, scope, projectDir)
	if err != nil {
		return entries
	}
	return editedServerEntry(entries, agent, mcp)
}

// editedServerEntry adds the server with our name in path, if it is not one a
// release wrote.
func editedServerEntry(entries []Entry, agent, path string) []Entry {
	var server any
	edited := false
	if agent == "codex" {
		server, edited = editedCodexServer(path)
	} else {
		m, _ := readJSONMap(path)
		servers, _ := m["mcpServers"].(map[string]any)
		server, edited = servers[skillsMCPName], editedServer(m)
	}
	if edited {
		table, _ := server.(map[string]any)
		command, _ := table["command"].(string)
		entries = append(entries, Entry{fmt.Sprintf("the server %s in %s", skillsMCPName, path), []string{command}})
	}
	return entries
}

// Notes says what an install or uninstall left for the user to look at.
func Notes(agent, scope, projectDir string) []string {
	var notes []string
	settings, err := configPath(agent, scope, projectDir)
	if err != nil {
		return nil
	}
	for _, entry := range EditedEntries(agent, scope, projectDir) {
		notes = append(notes, "kept "+entry.Name+": it was edited")
	}
	if agent == "agy" {
		for _, path := range userAgyFiles(settings) {
			notes = append(notes, fmt.Sprintf("kept %s: it holds content that Hypercompact did not write", path))
		}
	}
	if agent != "claude" || scope != "user" {
		return notes
	}
	dir, err := claudePluginDir()
	if err != nil {
		return notes
	}
	edited, _ := editedPluginFiles(dir) // Uninstall reports what cannot be read.
	for _, path := range edited {
		notes = append(notes, fmt.Sprintf("kept %s: it is not as Hypercompact wrote it", path))
	}
	if file := ClaudePluginDisabledIn(); file != "" {
		notes = append(notes, fmt.Sprintf("%s sets %s to false under enabledPlugins; the plugin stays turned off", file, pluginID))
	}
	if _, err := os.Stat(filepath.Join(dir, pluginFiles[0].name)); err == nil {
		for _, name := range []string{"settings.json", "settings.local.json"} {
			file := filepath.Join(filepath.Dir(settings), name)
			if b, err := os.ReadFile(file); err == nil && bytes.Contains(b, []byte(oldToolPrefix)) {
				notes = append(notes, fmt.Sprintf("%s names %s; the plugin's tools are called %s", file, oldToolPrefix, newToolPrefix))
			}
		}
	}
	return notes
}

// SettingsHaveHook reports whether the user, project or local settings run a
// Hypercompact hook for event. The plugin's copy then stays quiet, because the
// client would run both.
func SettingsHaveHook(event, cwd string) bool {
	if root := os.Getenv("CLAUDE_PROJECT_DIR"); root != "" {
		cwd = root
	}
	user, err := configPath("claude", "user", ".")
	if err != nil {
		return false
	}
	files := []string{user}
	if cwd != "" {
		files = append(files, filepath.Join(cwd, ".claude", "settings.json"), filepath.Join(cwd, ".claude", "settings.local.json"))
	}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil || !bytes.Contains(b, []byte("handle claude")) {
			continue
		}
		m, err := decodeJSON(b)
		if err != nil {
			continue
		}
		hooks, _ := m["hooks"].(map[string]any)
		groups, _ := hooks[event].([]any)
		if found, _ := findInstalledMode(groups, "handle claude"); found {
			return true
		}
	}
	return false
}

// LauncherEnv marks a client that `hypercomp claude --mode` started with hooks
// of its own.
// ponytail: commands run in that session inherit it, so a plain claude started
// from inside one gets no plugin hook for the events below. The hooks need the
// variable from the same environment, so it cannot be kept from those commands.
const LauncherEnv = "HYPERCOMP_LAUNCHER_HOOKS"

// launcherMatchers lists the events the launcher hooks, "" meaning every one.
var launcherMatchers = map[string]string{
	"SessionStart":       "compact",
	"PreToolUse":         "Bash",
	"PostToolUse":        "Bash|Grep|Glob|mcp__.*",
	"PostToolUseFailure": "Bash",
	"PreCompact":         "",
	"PostCompact":        "",
}

// LauncherHooks are the hooks `hypercomp claude --mode` passes in --settings.
func LauncherHooks(selfBin, mode string) map[string]any {
	entry := HookEntry(selfBin, "claude", mode)
	hooks := map[string]any{}
	for event, matcher := range launcherMatchers {
		group := map[string]any{"hooks": []any{entry}}
		if matcher != "" {
			group["matcher"] = matcher
		}
		hooks[event] = []any{group}
	}
	return hooks
}

// launcherRuns reports whether the launcher's hooks match this event. The
// plugin keeps the rest, such as a session start that is not a compaction.
func launcherRuns(event, source, tool string) bool {
	matcher, ok := launcherMatchers[event]
	subject := tool
	if event == "SessionStart" {
		subject = source
	}
	return ok && (matcher == "" || regexp.MustCompile("^(?:"+matcher+")$").MatchString(subject))
}

// PluginHookShadowed reports whether a hook started from the plugin folder has
// nothing to do, given the event the client sent.
func PluginHookShadowed(input []byte) bool {
	var event struct {
		Name   string `json:"hook_event_name"`
		Cwd    string `json:"cwd"`
		Source string `json:"source"`
		Tool   string `json:"tool_name"`
	}
	if os.Getenv("CLAUDE_PLUGIN_ROOT") == "" || json.Unmarshal(input, &event) != nil {
		return false
	}
	if os.Getenv(LauncherEnv) != "" && launcherRuns(event.Name, event.Source, event.Tool) {
		return true
	}
	return SettingsHaveHook(event.Name, event.Cwd)
}
