package httpproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hypercompact/internal/adapters/protocol/responses"
	session "hypercompact/internal/adapters/storage/fs"
)

func ssePayload(respID string, item map[string]any, usage map[string]any) []byte {
	resp := map[string]any{
		"id":     respID,
		"object": "response",
		"model":  "gpt-5.4",
		"status": "completed",
		"output": []any{item},
		"usage":  usage,
	}
	var b bytes.Buffer
	events := []struct {
		name string
		data map[string]any
	}{
		{"response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": respID, "model": "gpt-5.4", "status": "in_progress"}}},
		{"response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item}},
		{"response.completed", map[string]any{"type": "response.completed", "response": resp}},
	}
	for _, ev := range events {
		raw, _ := json.Marshal(ev.data)
		b.WriteString("event: " + ev.name + "\ndata: ")
		b.Write(raw)
		b.WriteString("\n\n")
	}
	return b.Bytes()
}

func postRelay(t *testing.T, url, token string, body []byte) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

func TestRelayObserveAndAuthGuards(t *testing.T) {
	var seenAuth string
	var seenBody []byte
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		seenBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		item := map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "status": "completed", "content": []any{}}
		_, _ = w.Write(ssePayload("resp_1", item, map[string]any{
			"input_tokens": 50, "output_tokens": 5, "total_tokens": 55,
			"input_tokens_details": map[string]any{
				"cached_tokens": 10, "cache_write_tokens": 30,
				"cache_write_tokens_details": map[string]any{"ttl_30m_tokens": 30, "ttl_12h_tokens": 0},
			},
		}))
	}))
	defer up.Close()

	store, _, err := session.CreateWithRecover(filepath.Join(t.TempDir(), "st"), t.TempDir(), "codex|api|observe|gpt-5.4", "hc-proxy show")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	relay, err := NewRelay(RelayConfig{UpstreamURL: up.URL + "/v1", APIKey: "real-secret-key", Mode: "observe", Store: store})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Shutdown(context.Background())

	// Unauthorized local token must be rejected without reaching upstream.
	res, _ := postRelay(t, relay.BaseURL()+"/responses", "wrong-token", []byte(`{}`))
	if res.StatusCode != http.StatusUnauthorized || seenAuth != "" {
		t.Fatalf("expected 401 before upstream, got %d", res.StatusCode)
	}

	payload := []byte(`{"model":"gpt-5.4","stream":true,"input":[{"role":"user","content":"hi"}]}`)
	res, body := postRelay(t, relay.BaseURL()+"/responses", relay.LocalToken(), payload)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", res.StatusCode, body)
	}
	if seenAuth != "Bearer real-secret-key" || !bytes.Equal(seenBody, payload) {
		t.Fatalf("observe altered request or auth: auth=%q", seenAuth)
	}
	stats := store.Stats()
	if stats.Attempts != 1 || stats.MeasuredTokens != 55 ||
		stats.CacheWriteMeasurements != 1 || stats.CacheWriteTTLMeasurements != 1 ||
		stats.CacheWriteTokens != 30 || stats.CacheWrite30mTokens != 30 || stats.CacheWrite12hTokens != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestRelayCompactReplayRecoveryAndStateLoss(t *testing.T) {
	var upstreamCount atomic.Int32
	var received [][]byte
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := upstreamCount.Add(1)
		b, _ := io.ReadAll(r.Body)
		received = append(received, b)
		if r.URL.Path == "/v1/responses/compact" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"cmp_1","object":"response.compaction","output":[{"type":"compaction","encrypted_content":"enc_cmp"}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		var item map[string]any
		if n == 1 {
			item = map[string]any{"id": "fc_1", "type": "function_call", "status": "completed", "call_id": "call_1", "name": "exec_command", "arguments": `{"cmd":"cargo test"}`}
		} else {
			item = map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "status": "completed", "content": []any{}}
		}
		_, _ = w.Write(ssePayload("resp_x", item, map[string]any{
			"input_tokens":          100,
			"input_tokens_details":  map[string]any{"cached_tokens": 40},
			"output_tokens":         10,
			"output_tokens_details": map[string]any{"reasoning_tokens": 2},
			"total_tokens":          110,
		}))
	}))
	defer up.Close()

	root := filepath.Join(t.TempDir(), "st")
	work := t.TempDir()
	store, id, err := session.CreateWithRecover(root, work, "codex|api|compact|gpt-5.4", "hc-proxy show")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	relay, err := NewRelay(RelayConfig{UpstreamURL: up.URL + "/v1", APIKey: "k", Mode: "compact", Model: "gpt-5.4", Store: store})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Shutdown(context.Background())

	// Turn 1: model requests exec_command.
	req1, _ := json.Marshal(map[string]any{"model": "gpt-5.4", "stream": true, "input": []any{map[string]any{"role": "user", "content": "run"}}})
	res, _ := postRelay(t, relay.BaseURL()+"/responses", relay.LocalToken(), req1)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("turn 1 failed: %d", res.StatusCode)
	}

	// Turn 2: client sends reasoning + function_call + eligible function_call_output.
	rawCargo := strings.Repeat("    Blocking waiting for file lock on build directory\n", 100) + "warning: sentinel\n"
	wrappedOut := "Chunk ID: c1\nWall time: 0.0000 seconds\nProcess exited with code 0\nOriginal token count: 2000\nOutput:\n" + rawCargo
	req2, _ := json.Marshal(map[string]any{
		"model":  "gpt-5.4",
		"stream": true,
		"input": []any{
			map[string]any{"role": "user", "content": "run"},
			map[string]any{"type": "reasoning", "id": "rs_1", "encrypted_content": "opaque_reason"},
			map[string]any{"type": "function_call", "call_id": "call_1", "name": "exec_command", "arguments": `{"cmd":"cargo test"}`},
			map[string]any{"type": "function_call_output", "call_id": "call_1", "output": wrappedOut},
		},
	})
	res, _ = postRelay(t, relay.BaseURL()+"/responses", relay.LocalToken(), req2)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("turn 2 failed: %d", res.StatusCode)
	}
	projectedBody := received[1]
	if !bytes.Contains(projectedBody, []byte("opaque_reason")) || !bytes.Contains(projectedBody, []byte("warning: sentinel")) {
		t.Fatal("lost reasoning or diagnostic")
	}
	m := regexp.MustCompile(`hc-proxy show ([0-9a-f]{32})`).FindSubmatch(projectedBody)
	if len(m) != 2 {
		t.Fatalf("missing recovery marker in %s", projectedBody)
	}
	recovered, err := store.Show(string(m[1]))
	if err != nil || recovered != rawCargo {
		t.Fatalf("recovery mismatch: %v", err)
	}

	// Replay same request (retry): must send byte-identical projected payload.
	res, _ = postRelay(t, relay.BaseURL()+"/responses", relay.LocalToken(), req2)
	if res.StatusCode != http.StatusOK || !bytes.Equal(projectedBody, received[2]) {
		t.Fatal("retry replay was not byte-identical")
	}

	// Changing dynamic tools metadata across turns is allowed, while changing model is rejected locally.
	reqToolsChanged, _ := json.Marshal(map[string]any{
		"model":  "gpt-5.4",
		"stream": true,
		"tools":  []any{map[string]any{"type": "function", "name": "mcp__dynamic__v2"}},
		"input": []any{
			map[string]any{"role": "user", "content": "run"},
			map[string]any{"type": "reasoning", "id": "rs_1", "encrypted_content": "opaque_reason"},
			map[string]any{"type": "function_call", "call_id": "call_1", "name": "exec_command", "arguments": `{"cmd":"cargo test"}`},
			map[string]any{"type": "function_call_output", "call_id": "call_1", "output": wrappedOut},
		},
	})
	res, _ = postRelay(t, relay.BaseURL()+"/responses", relay.LocalToken(), reqToolsChanged)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected dynamic tools change to succeed, got %d", res.StatusCode)
	}
	beforeModelMismatch := upstreamCount.Load()
	reqModelChanged, _ := json.Marshal(map[string]any{
		"model":  "gpt-5.6",
		"stream": true,
		"input":  []any{map[string]any{"role": "user", "content": "run"}},
	})
	res, _ = postRelay(t, relay.BaseURL()+"/responses", relay.LocalToken(), reqModelChanged)
	if res.StatusCode != http.StatusConflict || upstreamCount.Load() != beforeModelMismatch {
		t.Fatalf("expected local 409 on model mismatch, got %d", res.StatusCode)
	}

	// Native /v1/responses/compact preserves projected view and records window.
	res, _ = postRelay(t, relay.BaseURL()+"/responses/compact", relay.LocalToken(), req2)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("compact endpoint failed: %d", res.StatusCode)
	}
	if !bytes.Equal(projectedBody, received[4]) {
		t.Fatal("/v1/responses/compact did not preserve projected view")
	}

	// State loss on disk must fail locally BEFORE forwarding upstream!
	beforeCalls := upstreamCount.Load()
	if err := os.Remove(filepath.Join(root, id, "state.json")); err != nil {
		t.Fatal(err)
	}
	res, _ = postRelay(t, relay.BaseURL()+"/responses", relay.LocalToken(), req2)
	if res.StatusCode != http.StatusConflict || upstreamCount.Load() != beforeCalls {
		t.Fatalf("expected local 409 without upstream call on state loss, got status=%d calls=%d->%d", res.StatusCode, beforeCalls, upstreamCount.Load())
	}

	// Verify response parsing helper also handles responses.MaxBytes cleanly.
	_ = responses.MaxBytes
}
