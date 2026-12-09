package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAndUninstallRegistersMCPPreservingExisting(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude-cfg")
	codexDir := filepath.Join(home, ".codex-cfg")
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	t.Setenv("CODEX_HOME", codexDir)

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
	for _, agent := range []string{"claude", "codex", "agy"} {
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
	if !strings.Contains(string(geminiCfg), `"theme": "dark"`) || !strings.Contains(string(geminiCfg), `"hypercompact-skills"`) {
		t.Fatalf("unexpected gemini settings.json: %s", geminiCfg)
	}

	for _, agent := range []string{"claude", "codex", "agy"} {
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
	if !strings.Contains(string(geminiCfg), `"theme": "dark"`) || strings.Contains(string(geminiCfg), `hypercompact-skills`) {
		t.Fatalf("expected only hypercompact-skills removed from gemini: %s", geminiCfg)
	}
}

func TestInstallSkillUserAndProjectScopes(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude-cfg")
	projectDir := filepath.Join(home, "repo")
	t.Setenv("HOME", home)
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
