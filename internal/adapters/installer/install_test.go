package installer

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hypercompact/internal/domain/policy"
)

func TestInstallAndUninstallRegistersMCPPreservingExisting(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude-cfg")
	codexDir := filepath.Join(home, ".codex-cfg")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	t.Setenv("CODEX_HOME", codexDir)
	t.Setenv("XDG_CONFIG_HOME", "")

	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, ".claude.json"), []byte(`{"mcpServers":{"existing":{"command":"node"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte("model = \"gpt-5\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gemini", "settings.json"), []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	selfBin := "/usr/local/bin/hc-hooks"
	for _, agent := range policy.Agents {
		if _, err := Install(agent, "user", ".", "compact", selfBin); err != nil {
			t.Fatalf("Install(%s): %v", agent, err)
		}
	}

	statuses, err := InspectStatus("user", ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range statuses {
		if !st.Installed || !st.MCPInstalled {
			t.Fatalf("expected Installed and MCPInstalled true for %s, got %+v", st.Agent, st)
		}
	}

	// Verify existing user entries preserved.
	claudeMCP, _ := os.ReadFile(filepath.Join(claudeDir, ".claude.json"))
	if !strings.Contains(string(claudeMCP), `"existing"`) || !strings.Contains(string(claudeMCP), `"hypercompact-skills"`) {
		t.Fatalf("unexpected claude mcp config: %s", claudeMCP)
	}
	codexTOML, _ := os.ReadFile(filepath.Join(codexDir, "config.toml"))
	if !strings.Contains(string(codexTOML), `model = "gpt-5"`) || !strings.Contains(string(codexTOML), `[mcp_servers.hypercompact-skills]`) {
		t.Fatalf("unexpected codex config.toml: %s", codexTOML)
	}
	geminiCfg, _ := os.ReadFile(filepath.Join(home, ".gemini", "settings.json"))
	if !strings.Contains(string(geminiCfg), `"theme":"dark"`) || !strings.Contains(string(geminiCfg), `"hypercompact-skills"`) {
		t.Fatalf("unexpected gemini settings.json: %s", geminiCfg)
	}

	for _, agent := range policy.Agents {
		if _, err := Uninstall(agent, "user", "."); err != nil {
			t.Fatalf("Uninstall(%s): %v", agent, err)
		}
	}

	statuses, err = InspectStatus("user", ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range statuses {
		if st.Installed || st.MCPInstalled {
			t.Fatalf("expected Installed and MCPInstalled false after Uninstall for %s, got %+v", st.Agent, st)
		}
	}

	claudeMCP, _ = os.ReadFile(filepath.Join(claudeDir, ".claude.json"))
	if !strings.Contains(string(claudeMCP), `"existing"`) || strings.Contains(string(claudeMCP), `"hypercompact-skills"`) {
		t.Fatalf("expected only hypercompact-skills removed from claude: %s", claudeMCP)
	}
	codexTOML, _ = os.ReadFile(filepath.Join(codexDir, "config.toml"))
	if !strings.Contains(string(codexTOML), `model = "gpt-5"`) || strings.Contains(string(codexTOML), `hypercompact-skills`) {
		t.Fatalf("expected only hypercompact-skills removed from codex: %s", codexTOML)
	}
	geminiCfg, _ = os.ReadFile(filepath.Join(home, ".gemini", "settings.json"))
	if !strings.Contains(string(geminiCfg), `"theme":"dark"`) || strings.Contains(string(geminiCfg), `hypercompact-skills`) {
		t.Fatalf("expected only hypercompact-skills removed from gemini: %s", geminiCfg)
	}
}

func TestInstallSkillUserAndProjectScopes(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude-cfg")
	projectDir := filepath.Join(home, "repo")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)

	for _, agent := range []string{"claude", "codex", "agy"} {
		if IsSkillInstalled(agent, "user", projectDir) {
			t.Fatalf("expected user skill not installed initially for %s", agent)
		}
		path, err := InstallSkill(agent, "user", projectDir)
		if err != nil {
			t.Fatalf("InstallSkill(%s, user): %v", agent, err)
		}
		if !IsSkillInstalled(agent, "user", projectDir) {
			t.Fatalf("expected user skill installed at %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read installed skill %s: %v", path, err)
		}
		if !strings.Contains(string(data), "name: hypercompact") {
			t.Fatalf("unexpected SKILL.md content: %s", data)
		}

		projPath, err := InstallSkill(agent, "project", projectDir)
		if err != nil {
			t.Fatalf("InstallSkill(%s, project): %v", agent, err)
		}
		if !IsSkillInstalled(agent, "project", projectDir) {
			t.Fatalf("expected project skill installed at %s", projPath)
		}
		for _, scope := range []string{"user", "project"} {
			if err := UninstallSkill(agent, scope, projectDir); err != nil {
				t.Fatalf("UninstallSkill(%s, %s): %v", agent, scope, err)
			}
			if IsSkillInstalled(agent, scope, projectDir) {
				t.Fatalf("expected %s skill removed for %s", scope, agent)
			}
		}
	}
}

func TestLegacyHcHooksDetectionAndReplacement(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")

	claudeCfg := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudeCfg), 0700); err != nil {
		t.Fatal(err)
	}
	legacy := `{"hooks":{"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/old/bin/hc-hooks handle claude --mode observe"},{"type":"command","command":"echo user-keep"}]}]}}`
	if err := os.WriteFile(claudeCfg, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}

	statuses, err := InspectStatus("user", ".")
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, st := range statuses {
		if st.Agent == "claude" {
			found = true
			if !st.Installed || st.Mode != "observe" {
				t.Fatalf("expected legacy claude hook detected as observe, got %+v", st)
			}
		}
	}
	if !found {
		t.Fatal("claude status missing")
	}

	if _, err := Install("claude", "user", ".", "compact", "/usr/local/bin/hypercomp"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(claudeCfg)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "hc-hooks") {
		t.Fatalf("expected legacy hc-hooks entry replaced, got %s", s)
	}
	if !strings.Contains(s, "hypercomp' handle claude --mode compact") && !strings.Contains(s, "hypercomp handle claude --mode compact") {
		t.Fatalf("expected new hypercomp hook, got %s", s)
	}
	if !strings.Contains(s, "echo user-keep") {
		t.Fatalf("expected preserved user hook, got %s", s)
	}
}

func TestReinstallReplacesTheWebMatcher(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	cfg := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(cfg), 0700); err != nil {
		t.Fatal(err)
	}
	old := `{"hooks":{"PostToolUse":[{"matcher":"Bash|Grep|Glob|WebFetch|WebSearch|mcp__.*","hooks":[{"type":"command","command":"/old/bin/hypercomp handle claude --mode compact"}]}]}}`
	if err := os.WriteFile(cfg, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("claude", "user", ".", "compact", "/usr/local/bin/hypercomp"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); strings.Contains(s, "Web") || strings.Contains(s, "/old/bin") || !strings.Contains(s, `"Bash|Grep|Glob|mcp__.*"`) {
		t.Fatalf("old matcher not replaced: %s", s)
	}
}

func TestConfigRewritePreservesBigIntsAndSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.json")
	link := filepath.Join(dir, "link.json")
	if err := os.WriteFile(real, []byte(`{"big":12345678901234567890,"s":"a<b&c"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if err := upsertJSONMCP(link, "/bin/hc"); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced")
	}
	b, _ := os.ReadFile(real)
	if !strings.Contains(string(b), "12345678901234567890") || !strings.Contains(string(b), "a<b&c") {
		t.Fatalf("lossy rewrite: %s", b)
	}
	if fi, _ := os.Stat(real); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode changed: %v", fi.Mode())
	}
	dangling := filepath.Join(dir, "dangling.json")
	if err := os.Symlink(filepath.Join(dir, "missing.json"), dangling); err != nil {
		t.Fatal(err)
	}
	if err := upsertJSONMCP(dangling, "/bin/hc"); err == nil {
		t.Fatal("expected refusal for dangling symlink")
	}
}

func TestEditSharedRetriesOnConcurrentChange(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(p, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	err := insertJSON(p, noHooks, "", func(b []byte, doc *node, m map[string]any) ([]byte, error) {
		calls++
		if calls == 1 { // concurrent writer sneaks in
			if err := os.WriteFile(p, []byte(`{"a":1,"other":2}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return appendItem(b, nil, doc, "mcpServers", map[string]any{skillsMCPName: mcpServer("hypercomp")}), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `"other"`) || !strings.Contains(string(b), skillsMCPName) || calls != 2 {
		t.Fatalf("calls=%d content=%s", calls, b)
	}
}

func TestIsHypercompactCmdIsNotOverBroad(t *testing.T) {
	m := "handle claude"
	for _, c := range []string{
		"'/usr/bin/hypercomp' handle claude --mode compact",
		"hypercomp handle claude --mode observe",
		"/x/hc-hooks handle claude",
	} {
		if !isHypercompactCmd(c, m) {
			t.Errorf("should match %q", c)
		}
	}
	for _, c := range []string{
		"my-hypercomp-wrapper.sh handle claude",
		"echo hypercomp; ./foo handle claude",
		"/opt/notes/hypercomp/run.sh handle claude --mode x",
	} {
		if isHypercompactCmd(c, m) {
			t.Errorf("should not match %q", c)
		}
	}
}

func TestUninstallKeepsUserFilesAndHooks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "c"))
	if _, err := InstallSkill("claude", "user", "."); err != nil {
		t.Fatal(err)
	}
	sp, _ := SkillPath("claude", "user", ".")
	extra := filepath.Join(filepath.Dir(sp), "mine.md")
	if err := os.WriteFile(extra, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UninstallSkill("claude", "user", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatalf("user file removed: %v", err)
	}
	if _, err := os.Stat(sp); !os.IsNotExist(err) {
		t.Fatal("SKILL.md should be gone")
	}

	if _, err := Install("agy", "user", ".", "compact", "/bin/hypercomp"); err != nil {
		t.Fatal(err)
	}
	plug, _ := configPath("agy", "user", ".")
	extra = filepath.Join(plug, "mine.txt")
	os.WriteFile(extra, []byte("x"), 0o644)
	if _, err := Uninstall("agy", "user", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatalf("user file in plugin dir removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(plug, "plugin.json")); !os.IsNotExist(err) {
		t.Fatal("plugin.json should be gone")
	}
}

func TestInstallRollsBackHooksWhenMCPFails(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, "c")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	os.MkdirAll(cfg, 0o755)
	orig := `{"theme":"dark"}`
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(orig), 0o600)
	os.WriteFile(filepath.Join(cfg, ".claude.json"), []byte(`{broken`), 0o600) // MCP step fails
	if _, err := Install("claude", "user", ".", "compact", "/bin/hypercomp"); err == nil {
		t.Fatal("expected error")
	}
	b, _ := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if string(b) != orig {
		t.Fatalf("hooks not rolled back: %s", b)
	}
}

func TestTOMLEscapeRejectsControlChars(t *testing.T) {
	if err := upsertCodexTOMLMCP(filepath.Join(t.TempDir(), "c.toml"), "/bin/a\nb"); err == nil {
		t.Fatal("expected error")
	}
}

func TestWindowsHookPathWithSpaces(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows hook command")
	}
	const bin = `C:\Program Files\Dev's Tools\hypercomp.exe`
	for _, client := range []string{"claude", "codex"} {
		hook := HookEntry(bin, client, "compact")
		command := hook["command"].(string)
		want := `& 'C:\Program Files\Dev''s Tools\hypercomp.exe' handle ` + client + " --mode compact"
		if command != want || !isHypercompactCmd(command, "handle "+client) {
			t.Fatalf("Windows %s hook command: %s", client, command)
		}
		if client == "claude" && hook["shell"] != "powershell" {
			t.Fatal("Claude hook did not select PowerShell")
		}
	}
}

func TestStatusListsInstalledCompactionEvents(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	project := t.TempDir()
	for _, agent := range []string{"claude", "codex"} {
		if _, err := Install(agent, "project", project, "compact", "hypercomp"); err != nil {
			t.Fatal(err)
		}
	}
	statuses, err := InspectStatus("project", project)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range statuses[:2] {
		for _, event := range []string{"SessionStart", "PreCompact", "PostCompact"} {
			if !st.Installed || !strings.Contains(st.HookSurface, event) {
				t.Fatalf("missing %s from %s status: %+v", event, st.Agent, st)
			}
		}
	}
	// A legacy/partial install must not report compaction hooks that never ran.
	if err := writeAtomicBytes(statuses[1].ConfigPath, []byte(`{"hooks":{"PreToolUse":[{"hooks":[{"command":"hypercomp handle codex --mode compact"}]}],"PreCompact":[{"hooks":[{"command":"echo user hook"}]}]}}`)); err != nil {
		t.Fatal(err)
	}
	statuses, err = InspectStatus("project", project)
	if err != nil {
		t.Fatal(err)
	}
	if st := statuses[1]; !st.Installed || st.HookSurface != "PreToolUse" {
		t.Fatalf("unexpected partial install status: %+v", st)
	}
}

func TestOpenCodePluginInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	projectDir := filepath.Join(home, "repo")

	selfBin := `/opt/hc "quoted"/hypercomp`
	path, err := Install("opencode", "user", projectDir, "observe", selfBin)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "xdg", "opencode", "plugins", "hypercompact.js"); path != want {
		t.Fatalf("path = %s, want %s", path, want)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`const BIN = "/opt/hc \"quoted\"/hypercomp"`, `const MODE = "observe"`, `"hypercompact-skills"`,
		`command: [BIN, "skills", "mcp", "--evidence-workspace", "."]`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("plugin missing %q:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "__HYPERCOMP_") {
		t.Fatalf("unreplaced placeholder:\n%s", b)
	}

	project, err := Install("opencode", "project", projectDir, "compact", selfBin)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(projectDir, ".opencode", "plugins", "hypercompact.js"); project != want {
		t.Fatalf("project path = %s, want %s", project, want)
	}

	statuses, err := InspectStatus("user", projectDir)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, st := range statuses {
		if st.Agent == "opencode" {
			found = true
			if !st.Installed || !st.MCPInstalled || st.Mode != "observe" {
				t.Fatalf("unexpected opencode status: %+v", st)
			}
		}
	}
	if !found {
		t.Fatal("opencode missing from status")
	}

	// A user plugin with the same name that Hypercompact did not write is not reported as installed.
	if err := os.WriteFile(path, []byte("export default {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if isMCPInstalled("opencode", "user", projectDir) {
		t.Fatal("foreign plugin reported as MCP install")
	}
	if _, err := Uninstall("opencode", "user", projectDir); err == nil {
		t.Fatal("uninstall removed a foreign plugin")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("foreign plugin lost: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	for _, scope := range []string{"user", "project"} {
		if _, err := Uninstall("opencode", scope, projectDir); err != nil {
			t.Fatal(err)
		}
		if _, err := Uninstall("opencode", scope, projectDir); err != nil {
			t.Fatalf("second uninstall: %v", err)
		}
	}
	for _, p := range []string{path, project} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed", p)
		}
	}

	skill, err := SkillPath("opencode", "project", projectDir)
	if err != nil || skill != filepath.Join(projectDir, ".opencode", "skills", "hypercompact", "SKILL.md") {
		t.Fatalf("SkillPath = %s, %v", skill, err)
	}
}

func TestSettingsKeepTheirLineEndings(t *testing.T) {
	for name, eol := range map[string]string{"lf": "\n", "crlf": "\r\n"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			t.Setenv("CODEX_HOME", "")
			files := map[string]string{
				filepath.Join(home, ".claude", "settings.json"): "{\n  \"theme\": \"dark\"\n}\n",
				filepath.Join(home, ".claude.json"):             "{\n  \"a\": \"b\"\n}\n",
				filepath.Join(home, ".codex", "config.toml"):    "# mine\nmodel = \"x\"\n",
			}
			for path, text := range files {
				files[path] = strings.ReplaceAll(text, "\n", eol)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(files[path]), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 { // the second install replaces the first
				for _, agent := range []string{"claude", "codex"} {
					if _, err := Install(agent, "user", ".", "compact", "/usr/bin/hypercomp"); err != nil {
						t.Fatal(err)
					}
				}
			}
			for path, text := range files {
				got, _ := os.ReadFile(path)
				if string(got) == text || lineEnding(string(got)) != eol {
					t.Errorf("installed %s: %q", path, got)
				}
			}
			for _, agent := range []string{"claude", "codex"} {
				if _, err := Uninstall(agent, "user", "."); err != nil {
					t.Fatal(err)
				}
			}
			for path, text := range files {
				if got, _ := os.ReadFile(path); string(got) != text {
					t.Errorf("uninstalled %s: %q, want %q", path, got, text)
				}
			}
		})
	}
}

func TestRemovingCodexMCPLeavesOtherTextAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, text := range []string{"a = 1\r\nb = 2\n\n\n", "a = 1"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := removeCodexTOMLMCP(path); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != text {
			t.Errorf("%q became %q", text, got)
		}
	}
}
