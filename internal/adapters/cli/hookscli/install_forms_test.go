package hookscli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hypercompact/internal/adapters/installer"
)

func TestInstallFormsFromTheCommandLine(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, home)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	look, list, self := installer.LookPath, installer.ListPlugins, executable
	t.Cleanup(func() { installer.LookPath, installer.ListPlugins, executable = look, list, self })
	executable = func() (string, error) { return filepath.Join(home, "hypercomp"), nil }
	installer.ListPlugins = func() ([]byte, error) { return []byte(`[{"id":"hypercompact@skills-dir"}]`), nil }
	run := func(in string, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := Run(context.Background(), args, strings.NewReader(in), &out, &out); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}
	settings := filepath.Join(home, ".claude", "settings.json")

	// Without a claude to ask, a new setup goes into the settings file.
	run("", "install", "claude", "--mode", "observe")
	if _, err := os.Stat(settings); err != nil {
		t.Fatal(err)
	}
	installer.LookPath = func(string) (string, error) { return "claude", nil }
	installer.ListPlugins = func() ([]byte, error) { return nil, nil }
	if out := run("", "install", "claude"); !strings.Contains(out, "mode=observe") {
		t.Fatalf("mode not kept: %s", out)
	}
	installer.ListPlugins = func() ([]byte, error) { return []byte(`[{"id":"hypercompact@skills-dir"}]`), nil }
	if out := run("", "install", "claude", "--in-settings"); !strings.Contains(out, settings) {
		t.Fatalf("--in-settings: %s", out)
	}

	// A plugin hook stays quiet while the settings run the same event.
	t.Setenv("CLAUDE_PLUGIN_ROOT", home)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	event := `{"hook_event_name":"SessionStart","session_id":"s","cwd":` + quote(cwd) + `}`
	if out := run(event, "handle", "claude"); out != "" {
		t.Fatalf("shadowed hook answered: %s", out)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if out := run(event, "handle", "claude"); !strings.Contains(out, "additionalContext") {
		t.Fatalf("plugin hook silent: %q", out)
	}

	t.Setenv("CLAUDE_PLUGIN_ROOT", "")
	run("", "install", "claude")
	if err := os.WriteFile(settings, []byte(`{"enabledPlugins":{"hypercompact@skills-dir":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	installer.LookPath = look
	for _, verb := range []string{"status", "doctor"} {
		if out := run("", verb); !strings.Contains(out, "disabled by hypercompact@skills-dir in "+settings) {
			t.Fatalf("%s: %s", verb, out)
		}
	}
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

func TestUninstallSaysEachReasonOnce(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits do not block reading")
	}
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_STATE_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(name, home)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	skills := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(skills, 0o755); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(home, ".claude.json")
	if err := os.WriteFile(broken, []byte("{ nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(skills, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(skills, 0o755) })
	var out strings.Builder
	if err := uninstallCmd([]string{"claude"}, &out); err == nil {
		t.Fatal("uninstall succeeded")
	}
	for _, reason := range []string{"cannot be read", broken + " "} {
		if strings.Count(out.String(), reason) != 1 {
			t.Fatalf("%q is not said once:\n%s", reason, out.String())
		}
	}
}
