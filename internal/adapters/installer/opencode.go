package installer

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

//go:embed opencode_plugin.js
var opencodePluginTemplate string

// opencodeMarker identifies a plugin file written by Hypercompact.
const opencodeMarker = "Hypercompact plugin for OpenCode"

func opencodeUserDir(home string) string {
	if cfg := os.Getenv("XDG_CONFIG_HOME"); cfg != "" {
		return filepath.Join(cfg, "opencode")
	}
	return filepath.Join(home, ".config", "opencode")
}

// opencodePlugin renders the plugin with the binary path and mode as JS string literals.
func opencodePlugin(selfBin, mode string) []byte {
	lit := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	return []byte(strings.NewReplacer(
		"__HYPERCOMP_BIN__", lit(selfBin),
		"__HYPERCOMP_MODE__", lit(mode),
	).Replace(opencodePluginTemplate))
}
