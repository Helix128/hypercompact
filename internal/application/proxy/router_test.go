package proxy_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"hypercompact/internal/adapters/protocol/responses"
	"hypercompact/internal/adapters/storage/fs"
	"hypercompact/internal/application/proxy"
	"hypercompact/internal/domain/compact"
)

func TestCoordinator_DefaultVsOptInRouter(t *testing.T) {
	header := "| service_name         | region_code          | health_status        | latency_ms |\n" +
		"| -------------------- | -------------------- | -------------------- | ---------- |\n"
	var tb strings.Builder
	tb.WriteString(header)
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&tb, "| auth-gateway-%03d     | sa-east-1            | healthy              |         %2d |\n", i, 10+i%50)
	}
	table := tb.String()

	makeReq := func(callID string) []byte {
		wrappedOutput := "Chunk ID: c1\nWall time: 0.1 seconds\nProcess exited with code 0\nOutput:\n" + table
		payload := map[string]any{
			"model": "gpt-5.4",
			"input": []any{
				map[string]any{
					"type":      "function_call",
					"call_id":   callID,
					"name":      "exec_command",
					"arguments": `{"cmd":"cargo test"}`,
				},
				map[string]any{
					"type":    "function_call_output",
					"call_id": callID,
					"output":  wrappedOutput,
				},
			},
		}
		b, _ := json.Marshal(payload)
		return b
	}

	// 1. Default mode: New() keeps legacy projection behavior.
	root1 := filepath.Join(t.TempDir(), "sessions1")
	ws1 := t.TempDir()
	store1, _, err := fs.Create(root1, ws1, "hc-proxy")
	if err != nil {
		t.Fatalf("Create store1: %v", err)
	}
	defer store1.Close()
	sig1, err := responses.CallSignature("call_def", "exec_command", `{"cmd":"cargo test"}`)
	if err != nil {
		t.Fatalf("CallSignature: %v", err)
	}
	if err := store1.RecordCalls(map[string]string{"call_def": sig1}); err != nil {
		t.Fatalf("RecordCalls store1: %v", err)
	}
	coord1 := proxy.New(store1, responses.Codec{}, "compact", "gpt-5.4")
	out1, failKind, code, msg := coord1.PrepareOutbound(false, makeReq("call_def"))
	if failKind != 0 {
		t.Fatalf("default PrepareOutbound failed: %v %s %s", failKind, code, msg)
	}
	if len(out1) == 0 {
		t.Fatalf("expected non-empty outbound")
	}

	// 2. Opt-in router mode: NewWithRouter(..., true, DefaultCostPolicy()).
	root2 := filepath.Join(t.TempDir(), "sessions2")
	ws2 := t.TempDir()
	store2, _, err := fs.Create(root2, ws2, "hc-proxy")
	if err != nil {
		t.Fatalf("Create store2: %v", err)
	}
	defer store2.Close()
	sig2, err := responses.CallSignature("call_rtr", "exec_command", `{"cmd":"cargo test"}`)
	if err != nil {
		t.Fatalf("CallSignature: %v", err)
	}
	if err := store2.RecordCalls(map[string]string{"call_rtr": sig2}); err != nil {
		t.Fatalf("RecordCalls store2: %v", err)
	}
	coord2 := proxy.NewWithRouter(store2, responses.Codec{}, "compact", "gpt-5.4", true, compact.DefaultCostPolicy())
	out2, failKind, code, msg := coord2.PrepareOutbound(false, makeReq("call_rtr"))
	if failKind != 0 {
		t.Fatalf("routed PrepareOutbound failed: %v %s %s", failKind, code, msg)
	}
	if !strings.Contains(string(out2), "# table-schema (80 rows)") {
		t.Fatalf("expected routed codec/v1/table-schema view in outbound, got %s", string(out2))
	}
	if err := store2.VerifyPersisted(); err != nil {
		t.Fatalf("VerifyPersisted failed: %v", err)
	}

	// Exact recovery via Show increments LocalStoreReads/Hits without touching provider cache metrics.
	refs, err := store2.RecentRefs(4)
	if err != nil || len(refs) == 0 {
		t.Fatalf("expected persisted ref, got %v %v", refs, err)
	}
	recovered, err := store2.Show(refs[0])
	if err != nil || recovered != table {
		t.Fatalf("exact recovery failed: err=%v match=%v", err, recovered == table)
	}

	prov, local, plan := coord2.PressureTelemetry()
	if local.Reads != 1 || local.Hits != 1 || local.BytesScanned <= 0 {
		t.Fatalf("expected separated local store metrics (reads=1, hits=1), got %+v", local)
	}
	if prov.UnchangedPrefixTokens <= 0 || plan.RecommendedAction == "" {
		t.Fatalf("expected provider prefix metrics and pressure plan, got prov=%+v plan=%+v", prov, plan.RecommendedAction)
	}
}
