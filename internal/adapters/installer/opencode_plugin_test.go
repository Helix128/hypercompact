package installer

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The plugin must cache the SessionStart hint per session ID: each session gets
// its own result, repeated calls are byte-identical, and a failure is not retried.
func TestOpenCodePluginCachesSessionStartPerSession(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("node or POSIX shell not available")
	}
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	bin := filepath.Join(dir, "fakebin")
	script := "#!/bin/sh\n" +
		"in=$(cat)\n" +
		"echo x >> " + count + "\n" +
		"n=$(wc -l < " + count + " | tr -d ' ')\n" +
		"case \"$in\" in *bad*) exit 1;; esac\n" +
		"case \"$in\" in *\\\"s1\\\"*) id=s1;; *) id=s2;; esac\n" +
		"printf '{\"system\":\"hint-%s-%s\"}' \"$id\" \"$n\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.mjs"), opencodePlugin(bin, "observe"), 0o644); err != nil {
		t.Fatal(err)
	}
	driver := `import plugin from "./plugin.mjs"
let ctxHook
await plugin.setup({
  location: { directory: process.cwd() },
  mcp: { transform: async (fn) => fn({ get: () => true, set() {}, list: () => [] }) },
  session: { hook: async (name, fn) => { if (name === "context") ctxHook = fn } },
  tool: { hook: async () => {} },
})
const out = []
for (const id of ["s1", "s2", "s1", "s2", "bad", "bad"]) {
  const event = { sessionID: id, system: [] }
  await ctxHook(event)
  out.push(event.system.map((x) => x.text).join("|"))
}
console.log(JSON.stringify(out))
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
	want := `["hint-s1-1","hint-s2-2","hint-s1-1","hint-s2-2","",""]`
	if strings.TrimSpace(string(got)) != want {
		t.Fatalf("got %s want %s", got, want)
	}
	b, _ := os.ReadFile(count)
	if n := strings.Count(string(b), "x"); n != 4 {
		// 4 not 3: the always-failing "bad" session now spawns twice (AC-026 retry).
		t.Fatalf("spawns=%d want 4", n)
	}
}

// runRetryDriver runs one plugin setup against a fake binary (shell body) and
// returns the per-call hints for the given session IDs plus the spawn count.
func runRetryDriver(t *testing.T, body string, ids string) (string, int) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("node or POSIX shell not available")
	}
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	bin := filepath.Join(dir, "fakebin")
	script := "#!/bin/sh\ncat >/dev/null\necho x >> " + count + "\nn=$(wc -l < " + count + " | tr -d ' ')\n" + body
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.mjs"), opencodePlugin(bin, "observe"), 0o644); err != nil {
		t.Fatal(err)
	}
	driver := `import plugin from "./plugin.mjs"
let ctxHook
await plugin.setup({
  location: { directory: process.cwd() },
  mcp: { transform: async (fn) => fn({ get: () => true, set() {}, list: () => [] }) },
  session: { hook: async (name, fn) => { if (name === "context") ctxHook = fn } },
  tool: { hook: async () => {} },
})
const out = []
for (const id of ` + ids + `) {
  const event = { sessionID: id, system: [] }
  await ctxHook(event)
  out.push(event.system.map((x) => x.text).join("|"))
}
console.log(JSON.stringify(out))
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
	b, _ := os.ReadFile(count)
	return strings.TrimSpace(string(got)), strings.Count(string(b), "x")
}

func TestOpenCodePluginRetriesFirstFastFailureOnce(t *testing.T) {
	got, n := runRetryDriver(t, "[ \"$n\" = 1 ] && exit 1\nprintf '{\"system\":\"hint\"}'\n", `["s1", "s1", "s1"]`)
	if got != `["hint","hint","hint"]` || n != 2 {
		t.Fatalf("got %s spawns=%d want hint x3 and 2 spawns", got, n)
	}
}

func TestOpenCodePluginAlwaysFailingSessionSpawnsTwice(t *testing.T) {
	got, n := runRetryDriver(t, "exit 1\n", `["s1", "s1", "s1"]`)
	if got != `["","",""]` || n != 2 {
		t.Fatalf("got %s spawns=%d want empty x3 and 2 spawns", got, n)
	}
}

func TestOpenCodePluginDoesNotRetryTimeout(t *testing.T) {
	// ponytail: waits the real 10s TIMEOUT_MS; make it injectable if suite time matters.
	got, n := runRetryDriver(t, "exec sleep 30\n", `["s1", "s1"]`)
	if got != `["",""]` || n != 1 {
		t.Fatalf("got %s spawns=%d want empty x2 and 1 spawn", got, n)
	}
}

// Two concurrent first calls for one session share one SessionStart and get identical bytes.
func TestOpenCodePluginConcurrentFirstCallsShareOneSpawn(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("node or POSIX shell not available")
	}
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	bin := filepath.Join(dir, "fakebin")
	script := "#!/bin/sh\ncat >/dev/null\necho x >> " + count + "\nn=$(wc -l < " + count + " | tr -d ' ')\nprintf '{\"system\":\"hint-%s\"}' \"$n\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.mjs"), opencodePlugin(bin, "observe"), 0o644); err != nil {
		t.Fatal(err)
	}
	driver := `import plugin from "./plugin.mjs"
let ctxHook
await plugin.setup({
  location: { directory: process.cwd() },
  mcp: { transform: async (fn) => fn({ get: () => true, set() {}, list: () => [] }) },
  session: { hook: async (name, fn) => { if (name === "context") ctxHook = fn } },
  tool: { hook: async () => {} },
})
const evs = [0, 1, 2].map(() => ({ sessionID: "s1", system: [] }))
await Promise.all(evs.map((e) => ctxHook(e)))
console.log(JSON.stringify(evs.map((e) => e.system.map((x) => x.text).join("|"))))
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
	if want := `["hint-1","hint-1","hint-1"]`; strings.TrimSpace(string(got)) != want {
		t.Fatalf("got %s want %s", got, want)
	}
	b, _ := os.ReadFile(count)
	if n := strings.Count(string(b), "x"); n != 1 {
		t.Fatalf("spawns=%d want 1", n)
	}
}
