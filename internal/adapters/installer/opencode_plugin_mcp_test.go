package installer

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// AC-027: an execute.after event without a string `tool` must not throw, must not
// spawn the binary, and must leave the output unchanged. A normal event still folds.
func TestOpenCodePluginExecuteAfterWithoutToolIsNoop(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("node or POSIX shell not available")
	}
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	bin := filepath.Join(dir, "fakebin")
	script := "#!/bin/sh\n" +
		"cat >/dev/null\n" +
		"echo x >> " + count + "\n" +
		"printf '{\"content\":[{\"type\":\"text\",\"text\":\"folded\"}]}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.mjs"), opencodePlugin(bin, "observe"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An MCP server is registered so the hook reaches the `event.tool.startsWith` check.
	driver := `import plugin from "./plugin.mjs"
import { readFileSync, existsSync } from "node:fs"
const spawns = () => (existsSync("count") ? readFileSync("count", "utf8").split("\n").filter(Boolean).length : 0)
let toolHook
await plugin.setup({
  location: { directory: process.cwd() },
  mcp: { transform: async (fn) => fn({ get: () => true, set() {}, list: () => [["github"]] }) },
  session: { hook: async () => {} },
  tool: { hook: async (name, fn) => { if (name === "execute.after") toolHook = fn } },
})
const noTool = { sessionID: "s1", status: "completed", result: { output: "o", content: [{ type: "text", text: "raw" }] } }
const before = JSON.stringify(noTool)
let threw = false
try { await toolHook(noTool) } catch { threw = true }
const spawnsNoTool = spawns()
const unchanged = JSON.stringify(noTool) === before
const normal = { sessionID: "s1", tool: "grep", id: "t1", input: {}, status: "completed", result: { output: "o", content: [{ type: "text", text: "raw" }] } }
await toolHook(normal)
console.log(JSON.stringify({ threw, spawnsNoTool, unchanged, spawnsTotal: spawns(), folded: normal.result.content[0].text }))
`
	if err := os.WriteFile(filepath.Join(dir, "driver.mjs"), []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "driver.mjs")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+dir)
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, got)
	}
	want := `{"threw":false,"spawnsNoTool":0,"unchanged":true,"spawnsTotal":1,"folded":"folded"}`
	if strings.TrimSpace(string(got)) != want {
		t.Fatalf("got %s want %s", got, want)
	}
}
