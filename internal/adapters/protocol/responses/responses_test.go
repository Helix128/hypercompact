package responses

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestInspectAndPreparePreservesReasoningAndCompaction(t *testing.T) {
	sig, err := CallSignature("call_1", "exec_command", `{"cmd":"cargo test"}`)
	if err != nil {
		t.Fatal(err)
	}
	rawOut := "Chunk ID: abc123\nWall time: 0.0000 seconds\nProcess exited with code 0\nOriginal token count: 500\nOutput:\n" +
		strings.Repeat("    Blocking waiting for file lock on build directory\n", 10) + "warning: keep\n"
	req := map[string]any{
		"model":        "gpt-5.4",
		"instructions": "Be concise",
		"input": []any{
			map[string]any{"type": "compaction", "encrypted_content": "opaque_compaction_blob"},
			map[string]any{"type": "reasoning", "id": "rs_1", "encrypted_content": "opaque_reasoning_blob"},
			map[string]any{"type": "function_call", "call_id": "call_1", "name": "exec_command", "arguments": `{"cmd":"cargo test"}`},
			map[string]any{"type": "function_call_output", "call_id": "call_1", "output": rawOut},
		},
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}

	info, err := Inspect(body)
	if err != nil {
		t.Fatal(err)
	}
	if info.Model != "gpt-5.4" || info.CompactionBoundary == "" || len(info.Results) != 1 {
		t.Fatalf("unexpected info: %+v", info)
	}
	res := info.Results[0]
	if !res.EligibleShell || !res.Latest || res.CallSignature != sig {
		t.Fatalf("expected eligible latest shell result, got %+v", res)
	}

	patched, err := Prepare(body, map[string]string{"call_1": res.Prefix + "FOLDED\n"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(patched, []byte(`"encrypted_content":"opaque_compaction_blob"`)) ||
		!bytes.Contains(patched, []byte(`"encrypted_content":"opaque_reasoning_blob"`)) {
		t.Fatal("reasoning or compaction block was altered")
	}
	if !bytes.Contains(patched, []byte("FOLDED\\n")) {
		t.Fatalf("expected patched output, got %s", patched)
	}
}

func TestShellEligibilityGuards(t *testing.T) {
	validHeader := "Chunk ID: 111\nWall time: 0.1000 seconds\nProcess exited with code 0\nOriginal token count: 10\nOutput:\n"
	if _, _, ok := UnwrapShellOutput(validHeader + "ok\n"); !ok {
		t.Fatal("expected valid shell output")
	}
	for _, bad := range []string{
		"Chunk ID: 111\nProcess exited with code 1\nOutput:\nerr\n",
		"Process running with session ID 42\nOutput:\nwaiting\n",
		validHeader + "... (truncated 100 chars truncated)\n",
		validHeader + "1Warning: truncated output (original token count: 99999)\n",
		"Unknown header: x\nProcess exited with code 0\nOutput:\nok\n",
	} {
		if _, _, ok := UnwrapShellOutput(bad); ok {
			t.Fatalf("expected rejection for %q", bad)
		}
	}

	// Reject tty: true, escalated permissions, compound command, and hc-proxy show.
	for _, args := range []string{
		`{"cmd":"cargo test","tty":true}`,
		`{"cmd":"cargo test","sandbox_permissions":"require_escalated"}`,
		`{"cmd":"cargo test && cat secret"}`,
		`{"cmd":"hc-proxy show abcdef0123456789abcdef0123456789"}`,
	} {
		body, _ := json.Marshal(map[string]any{
			"model": "gpt-5.4",
			"input": []any{
				map[string]any{"type": "function_call", "call_id": "c1", "name": "exec_command", "arguments": args},
				map[string]any{"type": "function_call_output", "call_id": "c1", "output": validHeader + "ok\n"},
			},
		})
		info, err := Inspect(body)
		if err != nil {
			t.Fatal(err)
		}
		if info.Results[0].EligibleShell {
			t.Fatalf("expected ineligible shell for %s", args)
		}
	}
}

func TestDuplicateKeysRejected(t *testing.T) {
	if err := ValidateJSON([]byte(`{"model":"gpt-5.4","model":"other"}`)); err == nil {
		t.Fatal("expected duplicate JSON key rejection")
	}
}

func TestParseSSEResponseAndPartial(t *testing.T) {
	item := map[string]any{
		"id": "fc_1", "type": "function_call", "status": "completed",
		"call_id": "call_1", "name": "exec_command", "arguments": `{"cmd":"cargo test"}`,
	}
	resp := map[string]any{
		"id": "resp_1", "object": "response", "model": "gpt-5.4", "status": "completed",
		"output": []any{item},
		"usage": map[string]any{
			"input_tokens":          1000,
			"input_tokens_details":  map[string]any{"cached_tokens": 800},
			"output_tokens":         50,
			"output_tokens_details": map[string]any{"reasoning_tokens": 10},
			"total_tokens":          1050,
		},
	}
	ev1, _ := json.Marshal(map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
	ev2, _ := json.Marshal(map[string]any{"type": "response.completed", "response": resp})
	sse := append([]byte("event: response.output_item.done\ndata: "), ev1...)
	sse = append(sse, []byte("\n\nevent: response.completed\ndata: ")...)
	sse = append(sse, ev2...)
	sse = append(sse, []byte("\n\n")...)

	parsed, err := ParseResponse(sse)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Partial || parsed.Model != "gpt-5.4" || parsed.Calls["call_1"] == "" {
		t.Fatalf("unexpected parsed SSE: %+v", parsed)
	}
	if parsed.Usage.OrdinaryInputTokens == nil || *parsed.Usage.OrdinaryInputTokens != 200 {
		t.Fatalf("expected ordinary input 200, got %+v", parsed.Usage)
	}

	partial, err := ParseResponse(sse[:len(sse)-20])
	if err != nil {
		t.Fatal(err)
	}
	if !partial.Partial || len(partial.Calls) != 0 {
		t.Fatalf("expected partial SSE without attributed calls, got %+v", partial)
	}
}

func TestParseCacheWriteUsage(t *testing.T) {
	parsed, err := ParseResponse([]byte(`{"status":"completed","usage":{
		"input_tokens":1000,"output_tokens":20,"total_tokens":1020,
		"input_tokens_details":{"cached_tokens":200,"cache_write_tokens":300,
			"cache_write_tokens_details":{"ttl_30m_tokens":300,"ttl_12h_tokens":0}}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	usage := parsed.Usage
	for _, check := range []struct {
		name string
		got  *int64
		want int64
	}{
		{"ordinary input", usage.OrdinaryInputTokens, 500},
		{"cache writes", usage.CacheWriteTokens, 300},
		{"30m writes", usage.CacheWrite30mTokens, 300},
		{"12h writes", usage.CacheWrite12hTokens, 0},
	} {
		if check.got == nil || *check.got != check.want {
			t.Errorf("%s: expected %d in %+v", check.name, check.want, usage)
		}
	}
}
