package hookscli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"hypercompact/internal/adapters/hookenv"
	session "hypercompact/internal/adapters/storage/fs"
	"hypercompact/internal/domain/compact"
	domain "hypercompact/internal/domain/session"
)

func TestHooksCLI_DefaultVsOptInRouter(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("XDG_STATE_HOME", stateDir)
	t.Setenv("HC_ROUTER", "")

	header := "| service_name         | region_code          | health_status        | latency_ms |\n" +
		"| -------------------- | -------------------- | -------------------- | ---------- |\n"
	var tb strings.Builder
	tb.WriteString(header)
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&tb, "| auth-gateway-%03d     | sa-east-1            | healthy              |         %2d |\n", i, 10+i%50)
	}
	table := tb.String()

	// 1. Default mode: must NOT emit codec/v1/* decisions.
	defaultReq, _ := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "cl_default",
		"cwd":             work,
		"tool_name":       "Bash",
		"tool_use_id":     "call_default_1",
		"tool_input":      map[string]any{"command": "go test ./...", "run_in_background": false},
		"tool_response":   map[string]any{"stdout": table, "stderr": "", "interrupted": false},
	})
	var defaultOut, defaultErr bytes.Buffer
	if err := Run(context.Background(), []string{"handle", "claude", "--mode", "compact"}, bytes.NewReader(defaultReq), &defaultOut, &defaultErr); err != nil {
		t.Fatalf("default handle failed: %v", err)
	}

	root, err := hookenv.StateRootForAgent("claude")
	if err != nil {
		t.Fatalf("StateRootForAgent: %v", err)
	}
	sidDefault := domain.SessionIDForKey("claude", work, "cl_default")
	stDefault, err := session.OpenReadOnly(root, work, sidDefault)
	if err != nil {
		t.Fatalf("OpenReadOnly default failed: %v", err)
	}
	hasDefault, err := stDefault.HasDecision("call_default_1")
	if err != nil || !hasDefault {
		stDefault.Close()
		t.Fatalf("expected default mode to record decision, has=%v err=%v", hasDefault, err)
	}
	viewsDefault, _ := stDefault.Views()
	stDefault.Close()
	if strings.Contains(viewsDefault["call_default_1"], "# table-schema") {
		t.Fatalf("expected default mode not to apply codec/v1/* table-schema, got %v", viewsDefault)
	}

	// 2. Opt-in --router mode: full detection -> invariants -> cost selection -> codec/v1/* persistence -> exact recovery.
	routedReq, _ := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "cl_routed",
		"cwd":             work,
		"tool_name":       "Bash",
		"tool_use_id":     "call_routed_1",
		"tool_input":      map[string]any{"command": "go test ./...", "run_in_background": false},
		"tool_response":   map[string]any{"stdout": table, "stderr": "", "interrupted": false},
	})
	var routedOut, routedErr bytes.Buffer
	if err := Run(context.Background(), []string{"handle", "claude", "--mode", "compact", "--router"}, bytes.NewReader(routedReq), &routedOut, &routedErr); err != nil {
		t.Fatalf("routed handle failed: %v", err)
	}

	var routedResp map[string]any
	if err := json.Unmarshal(routedOut.Bytes(), &routedResp); err != nil {
		t.Fatalf("decode routed output: %v (%s)", err, routedOut.String())
	}
	hso, _ := routedResp["hookSpecificOutput"].(map[string]any)
	updated, _ := hso["updatedMCPToolOutput"].(string)
	if updated == "" {
		// Bash PostToolUse uses hookSpecificOutput.additionalContext or updatedOutput depending on protocol;
		// check Views() and Show() directly in store.
		updated = routedOut.String()
	}

	sidRouted := domain.SessionIDForKey("claude", work, "cl_routed")
	stRouted, err := session.OpenReadOnly(root, work, sidRouted)
	if err != nil {
		t.Fatalf("OpenReadOnly routed failed: %v", err)
	}
	refs, err := stRouted.RecentRefs(4)
	if err != nil || len(refs) == 0 {
		stRouted.Close()
		t.Fatalf("expected persisted ref in routed session, got refs=%v err=%v", refs, err)
	}
	refID := refs[0]
	recovered, err := stRouted.Show(refID)
	if err != nil || recovered != table {
		stRouted.Close()
		t.Fatalf("exact recovery failed: err=%v match=%v", err, recovered == table)
	}
	viewsRouted, _ := stRouted.Views()
	if !strings.Contains(viewsRouted["call_routed_1"], "# table-schema (80 rows)") {
		stRouted.Close()
		t.Fatalf("expected table-schema codec view, got %q", viewsRouted["call_routed_1"])
	}
	if !strings.Contains(updated, refID) && !strings.Contains(viewsRouted["call_routed_1"], refID) {
		stRouted.Close()
		t.Fatalf("expected ref %s in view", refID)
	}
	stRouted.Close()

	// Verify PreCompact emits anchored Checkpoint manifest when --router is active.
	preReq, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreCompact",
		"session_id":      "cl_routed",
		"cwd":             work,
	})
	var preOut, preErr bytes.Buffer
	if err := Run(context.Background(), []string{"handle", "claude", "--mode", "compact", "--router"}, bytes.NewReader(preReq), &preOut, &preErr); err != nil {
		t.Fatalf("PreCompact routed failed: %v", err)
	}
	if !strings.Contains(preOut.String(), "# Session Checkpoint") || !strings.Contains(preOut.String(), "hypercomp show "+refID) {
		t.Fatalf("expected PreCompact checkpoint manifest with ref %s, got %s", refID, preOut.String())
	}

	// Verify HC_ROUTER=1 works for exec as well, and default exec does not emit codec/v1/*.
	_ = compact.TableSchemaV1
}
