package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fs "hypercompact/internal/adapters/storage/fs"
	"hypercompact/internal/domain/session"
)

func listing() string {
	var b strings.Builder
	for i := range 200 {
		fmt.Fprintf(&b, "internal/very/long/package/path/sub_%d/file_%03d.go\n", i%6, i)
	}
	return b.String()
}

func tool(name, id, agent string) map[string]any {
	e := map[string]any{"hook_event_name": "PostToolUse", "tool_name": name, "tool_use_id": id, "tool_response": listing()}
	if agent != "" {
		e["agent_id"] = agent
	}
	return e
}

func setup(t *testing.T) (work, stateDir string) {
	work, stateDir = t.TempDir(), t.TempDir()
	t.Chdir(work)
	t.Setenv("HC_HOOKS_STATE_DIR", stateDir)
	return work, stateDir
}

func stateFile(stateDir, work string) string {
	return filepath.Join(stateDir, "claude", session.SessionIDForKey("claude", work, "claude_exit_sess"), "state.json")
}

// Web results stay whole even for an agent with a shell, which is what an older
// installed matcher still sends to the hook.
func TestWebResultsStayWhole(t *testing.T) {
	work, _ := setup(t)
	call(t, work, bash("ls", "a\n", 0))
	for _, name := range []string{"WebFetch", "WebSearch"} {
		if got := call(t, work, tool(name, name, "")); got != "{}\n" {
			t.Fatalf("%s was changed: %s", name, got)
		}
	}
}

func TestSearchAndMCPNeedTheAgentsOwnShell(t *testing.T) {
	work, _ := setup(t)
	whole := func(name, id, agent string) bool {
		t.Helper()
		return call(t, work, tool(name, id, agent)) == "{}\n"
	}
	for _, name := range []string{"Grep", "Glob", "mcp__demo__list"} {
		if !whole(name, "early-"+name, "") {
			t.Fatalf("%s shortened before any Bash call", name)
		}
	}
	call(t, work, bash("ls", "a\n", 0))
	if !whole("Grep", "sub", "agent-a") {
		t.Fatal("subagent used its parent's shell")
	}
	if whole("Grep", "main", "") {
		t.Fatal("main conversation not shortened after Bash")
	}
	event := bash("ls", "a\n", 0)
	event["agent_id"] = "agent-a"
	call(t, work, event)
	if whole("Grep", "sub-after", "agent-a") {
		t.Fatal("subagent not shortened after its own Bash call")
	}
	if !whole("Grep", "other", "agent-b") {
		t.Fatal("subagent used a sibling's shell")
	}
}

func TestEveryBashOutcomeCounts(t *testing.T) {
	background := bash("sleep 1", "", 0)
	background["tool_input"].(map[string]any)["run_in_background"] = true
	for name, event := range map[string]map[string]any{
		"success":    bash("pytest -v", strings.Repeat("x PASSED\n", 200), 0),
		"failed":     {"hook_event_name": "PostToolUseFailure", "tool_name": "Bash", "tool_use_id": "f", "error": "Exit code 1"},
		"ineligible": bash("cat notes.txt", "a\n", 0),
		"background": background,
		"odd shape":  {"hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_use_id": "o", "tool_response": "text"},
	} {
		t.Run(name, func(t *testing.T) {
			work, stateDir := setup(t)
			event["agent_id"] = "agent-a"
			call(t, work, event)
			if call(t, work, tool("Grep", "g", "agent-a")) == "{}\n" {
				t.Fatal("Bash call was not counted")
			}
			stat := func() os.FileInfo {
				info, err := os.Stat(stateFile(stateDir, work))
				if err != nil {
					t.Fatal(err)
				}
				os.SameFile(info, info) // Windows reads the identity on first use
				return info
			}
			before := stat()
			call(t, work, bash("cat notes.txt", "a\n", 0)) // first call of the main agent writes
			recorded := stat()
			if os.SameFile(before, recorded) {
				t.Fatal("new agent was not written")
			}
			call(t, work, bash("cat notes.txt", "a\n", 0))
			if !os.SameFile(recorded, stat()) {
				t.Fatal("known agent caused another state write")
			}
		})
	}
}

func TestUnreadableOrOlderStateKeepsResultsWhole(t *testing.T) {
	work, stateDir := setup(t)
	call(t, work, bash("ls", "a\n", 0))
	path := stateFile(stateDir, work)

	// State written by v1.2.0 has no shell set: it loads and results stay whole.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "shells")
	old, _ := json.Marshal(doc)
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := fs.OpenReadOnly(filepath.Join(stateDir, "claude"), work, filepath.Base(filepath.Dir(path)))
	if err != nil || s.HasShell("") {
		t.Fatalf("older state: %v", err)
	}
	if got := call(t, work, tool("Grep", "old", "")); got != "{}\n" {
		t.Fatalf("shortened without a recorded shell: %s", got)
	}

	call(t, work, bash("ls", "a\n", 0))
	if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := call(t, work, tool("Grep", "broken", "")); got != "{}\n" {
		t.Fatalf("shortened with unreadable state: %s", got)
	}

	// State that can be neither read nor moved aside, so nor written.
	aside := path + ".corrupt"
	for _, p := range []string{path, aside} {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{path, filepath.Join(aside, "taken")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	call(t, work, bash("ls", "a\n", 0))
	if got := call(t, work, tool("Grep", "dir", "")); got != "{}\n" {
		t.Fatalf("shortened with unwritable state: %s", got)
	}
}
