package installer

import (
	"os"
	"os/exec"
	"testing"
)

var realListPlugins = ListPlugins

// No test may start a client or write outside a temporary home.
func TestMain(m *testing.M) {
	state, err := os.MkdirTemp("", "hc-state-")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_STATE_HOME", state)
	for _, name := range []string{"CLAUDE_PLUGIN_ROOT", "CLAUDE_PROJECT_DIR", LauncherEnv} {
		os.Unsetenv(name)
	}
	LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	ListPlugins = func() ([]byte, error) { return nil, errNoClaude }
	code := m.Run()
	os.RemoveAll(state)
	os.Exit(code)
}
