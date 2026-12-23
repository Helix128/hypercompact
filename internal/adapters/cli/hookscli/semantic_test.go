package hookscli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"hypercompact/internal/adapters/protocol/claude"
)

type semanticTransport func(*http.Request) (*http.Response, error)

func (f semanticTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func semanticHookRequest(tb testing.TB, cwd, id, output string) []byte {
	tb.Helper()
	body, err := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse", "session_id": "semantic-session", "cwd": cwd,
		"tool_name": "Bash", "tool_use_id": id, "tool_input": map[string]string{"command": "go test ./..."},
		"tool_response": map[string]any{"stdout": output, "stderr": "", "interrupted": false, "exitCode": 0},
	})
	if err != nil {
		tb.Fatal(err)
	}
	return body
}

func semanticNarrative() string {
	var b strings.Builder
	for i := 0; i < 36; i++ {
		fmt.Fprintf(&b, "ordinary narrative entry %c%c: the operation finished during routine coordination and the participants recorded observations about their process. The final account describes the sequence of work, the various interactions across the team, and the general outcome of the exercise in plain language for later review.\n", 'a'+i/26, 'a'+i%26)
	}
	return b.String()
}

func TestSemanticOptInHooksAndExec(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var calls, status atomic.Int64
	arrived := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "local-mock-key" {
			t.Error("unexpected request to mock")
		}
		switch code := status.Load(); code {
		case 0:
			fmt.Fprint(w, `{"stop_reason":"end_turn","content":[{"type":"text","text":"Operation completed."}]}`)
		case -1:
			w.(http.Flusher).Flush()
			arrived <- struct{}{}
			<-r.Context().Done()
		case -2:
			fmt.Fprint(w, `{"stop_reason":"end_turn","content":[{"type":"text","text":"Operation abbreviated."}]}`)
		default:
			w.WriteHeader(int(code))
		}
	}))
	defer server.Close()
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := http.DefaultTransport
	http.DefaultTransport = semanticTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "api.anthropic.com" || r.URL.Path != "/v1/messages" {
			return nil, errors.New("unexpected HTTP destination")
		}
		if status.Load() == -3 {
			calls.Add(1)
			return nil, errors.New("mock network failure")
		}
		local := r.Clone(r.Context())
		local.URL.Scheme, local.URL.Host, local.Host = endpoint.Scheme, endpoint.Host, endpoint.Host
		return transport.RoundTrip(local)
	})
	defer func() { http.DefaultTransport = transport }()

	handle := func(ctx context.Context, req []byte, mode string, router bool) string {
		t.Helper()
		var output, stderr bytes.Buffer
		args := []string{"handle", "claude", "--mode", mode, fmt.Sprintf("--router=%t", router)}
		if err := Run(ctx, args, bytes.NewReader(req), &output, &stderr); err != nil || stderr.Len() != 0 {
			t.Fatalf("handle error %v, stderr %q", err, stderr.String())
		}
		return output.String()
	}
	stats := func() map[string]json.RawMessage {
		t.Helper()
		var output bytes.Buffer
		if err := Run(context.Background(), []string{"stats", "--agent", "claude"}, strings.NewReader(""), &output, io.Discard); err != nil {
			t.Fatal(err)
		}
		var parsed struct{ Stats map[string]json.RawMessage }
		if err := json.Unmarshal(output.Bytes(), &parsed); err != nil {
			t.Fatal(err)
		}
		return parsed.Stats
	}
	ctx := context.Background()
	original := semanticNarrative()
	t.Setenv("ANTHROPIC_API_KEY", "local-mock-key")
	t.Setenv("HC_AI_FALLBACK", "0")
	req := semanticHookRequest(t, cwd, "off", original)
	var base bytes.Buffer
	if err := claude.HandleWithRouter("hypercomp", "compact", true, bytes.NewReader(req), &base); err != nil {
		t.Fatal(err)
	}
	if got := handle(ctx, req, "compact", true); got != base.String() || got != "{}\n" {
		t.Fatalf("disabled output bytes changed or fixture folded, lengths %d and %d", len(got), base.Len())
	}
	foldRequest := semanticHookRequest(t, cwd, "off-fold", strings.Repeat("ok line\n", 1200))
	base.Reset()
	if err := claude.HandleWithRouter("hypercomp", "compact", true, bytes.NewReader(foldRequest), &base); err != nil {
		t.Fatal(err)
	}
	if got := handle(ctx, foldRequest, "compact", true); got != base.String() || !strings.Contains(got, "hypercomp show ") {
		t.Fatal("disabled hook changed deterministic fold bytes")
	}
	if _, ok := stats()["ai_attempted"]; ok {
		t.Fatal("stats exposed AI counters before an attempt")
	}

	t.Setenv("HC_AI_FALLBACK", "1")
	t.Setenv("ANTHROPIC_API_KEY", "")
	handle(ctx, semanticHookRequest(t, cwd, "no-key", original), "compact", true)
	t.Setenv("ANTHROPIC_API_KEY", "local-mock-key")
	handle(ctx, semanticHookRequest(t, cwd, "no-router", original), "compact", false)
	handle(ctx, semanticHookRequest(t, cwd, "observe", original), "observe", true)
	handle(ctx, semanticHookRequest(t, cwd, "small", original[:6143]), "compact", true)
	large := strings.ReplaceAll(strings.Repeat(original, 10), "\n", " ")
	if got := handle(ctx, semanticHookRequest(t, cwd, "large", large), "compact", true); got != "{}\n" {
		t.Fatal("oversized fixture should remain literal")
	}
	fold := handle(ctx, semanticHookRequest(t, cwd, "codec", strings.Repeat("ok line\n", 1200)), "compact", true)
	if !strings.Contains(fold, "hypercomp show ") || calls.Load() != 0 {
		t.Fatalf("deterministic gates or fold failed: remote calls = %d, folded = %t", calls.Load(), strings.Contains(fold, "hypercomp show "))
	}

	req = semanticHookRequest(t, cwd, "accept", original)
	view := handle(ctx, req, "compact", true)
	if calls.Load() != 1 || !strings.Contains(view, "Operation completed.") || !strings.Contains(view, "[recover: hypercomp show ") {
		t.Fatalf("expected one accepted hook summary, calls = %d", calls.Load())
	}
	if got := handle(ctx, req, "compact", true); got != view || calls.Load() != 1 {
		t.Fatal("opted-in hook replay changed bytes or contacted remote")
	}
	t.Setenv("HC_AI_FALLBACK", "0")
	t.Setenv("ANTHROPIC_API_KEY", "")
	if got := handle(ctx, req, "compact", true); got != view || calls.Load() != 1 {
		t.Fatal("replay changed bytes or contacted remote")
	}
	t.Setenv("HC_AI_FALLBACK", "1")
	t.Setenv("ANTHROPIC_API_KEY", "local-mock-key")
	for i, code := range []int64{401, 429, 503, -3, -1, -2} {
		status.Store(code)
		body := original
		if code == -2 {
			body += "src/build.go:17:4: error: failed assertion\n"
		}
		requestCtx := ctx
		cancel := func() {}
		if code == -1 {
			// Once the call is there, so a slow computer cannot stop it before.
			requestCtx, cancel = context.WithCancel(ctx)
			go func(stop func()) { <-arrived; stop() }(cancel)
		}
		got := handle(requestCtx, semanticHookRequest(t, cwd, fmt.Sprintf("failure-%d", i), body), "compact", true)
		cancel()
		if got != "{}\n" || calls.Load() != int64(i+2) {
			t.Fatalf("remote failure %d did not return a neutral hook response: %q, calls %d", code, got, calls.Load())
		}
	}
	st := stats()
	for key, want := range map[string]string{
		"ai_attempted": "7", "ai_accepted": "1", "ai_rejected_invariants": "1",
		"ai_rejected_savings": "0", "ai_failed_or_timeout": "5",
	} {
		if string(st[key]) != want {
			t.Errorf("stats %s = %s, want %s", key, st[key], want)
		}
	}

	status.Store(0)
	execArgs := append([]string{"exec", "--agent", "codex", "--session", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "--call-id", "semantic-exec", "--router", "--"}, hookExecFixture(t, "data", original)...)
	runExec := func() string {
		t.Helper()
		var output, stderr bytes.Buffer
		if err := Run(ctx, execArgs, strings.NewReader(""), &output, &stderr); err != nil || stderr.Len() != 0 {
			t.Fatalf("exec error %v, stderr %q", err, stderr.String())
		}
		return output.String()
	}
	execView := runExec()
	if calls.Load() != 8 || !strings.Contains(execView, "Operation completed.") {
		t.Fatal("expected one accepted exec summary")
	}
	if got := runExec(); got != execView || calls.Load() != 8 {
		t.Fatal("opted-in exec replay changed bytes or contacted remote")
	}
	t.Setenv("HC_AI_FALLBACK", "0")
	if got := runExec(); got != execView || calls.Load() != 8 {
		t.Fatal("exec replay changed bytes or contacted remote")
	}
	execArgs[6] = "off"
	if got := runExec(); got != original || calls.Load() != 8 {
		t.Fatal("opt-out changed exec bytes or contacted remote")
	}
	t.Setenv("HC_AI_FALLBACK", "1")
	status.Store(503)
	execArgs[6] = "failed"
	if got := runExec(); got != original || calls.Load() != 9 {
		t.Fatal("exec failure changed deterministic bytes or added a request")
	}
}
