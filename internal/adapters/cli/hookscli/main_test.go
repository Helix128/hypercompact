package hookscli

import (
	"os"
	"os/exec"
	"testing"

	"hypercompact/internal/adapters/installer"
)

// No test may start a client or write outside a temporary home.
func TestMain(m *testing.M) {
	state, err := os.MkdirTemp("", "hc-state-")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_STATE_HOME", state)
	os.Unsetenv("CLAUDE_PLUGIN_ROOT")
	installer.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	installer.ListPlugins = func() ([]byte, error) { return nil, nil }
	code := m.Run()
	os.RemoveAll(state)
	os.Exit(code)
}
