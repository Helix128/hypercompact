package claudecli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"hypercompact/internal/session"
)

func raw(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

type object = map[string]any

func msg(role string, content any) object { return object{"role": role, "content": content} }

const model = "claude-sonnet-4-6"

func apiBody(msgs []object) []byte {
	return raw(object{"model": model, "max_tokens": 128, "messages": msgs})
}
func apiResponse(stop string, blocks ...object) []byte {
	return raw(object{"id": "msg_test", "model": model, "role": "assistant", "type": "message", "stop_reason": stop, "content": blocks})
}

func TestMessagesRoundTripAndNativeCompaction(t *testing.T) {
	root := t.TempDir() + "/sessions"
	work := t.TempDir()
	p := policy{"api", "compact", model, ""}
	s, id, e := session.Create(root, work, p.String())
	if e != nil {
		t.Fatal(e)
	}
	defer func() { s.Close() }()
	var received [][]byte
	var next []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received = append(received, b)
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "fixture" || r.Header.Get("anthropic-version") != "2023-06-01" {
			t.Error("incorrect API request")
		}
		if bytes.Contains(next, []byte(`"stop_reason":"compaction"`)) && !strings.Contains(r.Header.Get("anthropic-beta"), "compact-2026-09-04") {
			t.Error("missing compaction beta")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(next)
	}))
	defer server.Close()
	invoke := func(b []byte) error {
		t.Helper()
		var out bytes.Buffer
		err := send(context.Background(), server.Client(), server.URL+"/v1/messages", "fixture", "", p, s, b, &out)
		if err == nil && !bytes.Equal(next, out.Bytes()) {
			t.Fatal("provider response changed")
		}
		return err
	}
	must := func(b []byte) {
		t.Helper()
		if err := invoke(b); err != nil {
			t.Fatal(err)
		}
	}
	reject := func(b []byte) {
		t.Helper()
		n := len(received)
		if err := invoke(b); err == nil || n != len(received) {
			t.Fatal("divergent history reached upstream")
		}
	}
	call := object{"type": "tool_use", "name": "Bash", "id": "toolu_one", "input": object{"command": "cargo test"}}
	think := object{"type": "thinking", "signature": "signature", "thinking": ""}
	history := []object{msg("user", "Run tests")}
	next = apiResponse("tool_use", think, call)
	must(apiBody(history))
	original := strings.Repeat("    Blocking waiting for file lock on build directory\n", 100) + "warning: sentinel\n"
	output := object{"type": "tool_result", "tool_use_id": "toolu_one", "content": original}
	history = append(history, msg("assistant", []object{think, call}), msg("user", []object{output}))
	next = apiResponse("end_turn", object{"type": "text", "text": "done"})
	must(apiBody(history))
	projected := append([]byte{}, received[1]...)
	ref := regexp.MustCompile(`hc-claude show ([a-f0-9]{32})`).FindSubmatch(projected)
	if len(ref) != 2 || !bytes.Contains(projected, []byte("warning: sentinel")) {
		t.Fatal("missing projected evidence")
	}
	v, e := s.Show(string(ref[1]))
	if e != nil || v != original {
		t.Fatal("original recovery failed")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = session.Open(root, work, id, p.String())
	if e != nil {
		t.Fatal(e)
	}
	must(apiBody(history))
	if !bytes.Equal(projected, received[2]) {
		t.Fatal("replay changed after reopen")
	}
	output["content"] = "altered"
	reject(apiBody(history))
	output["content"] = original
	next = apiResponse("end_turn", object{"type": "text", "text": "ok"})
	history = append(history, msg("assistant", "done"), msg("user", "continue"))
	must(apiBody(history))
	block := object{"type": "compaction", "content": "summary", "signature": "signed"}
	next = apiResponse("compaction", block)
	short, _, e := (contextOptions{operation: "summarize"}).apply(apiBody(history[:3]), "")
	if e != nil {
		t.Fatal(e)
	}
	must(short)
	bad := []object{msg("assistant", []object{block}), msg("user", "missing kept turns")}
	reject(apiBody(bad))
	window := append([]object{msg("assistant", []object{block})}, history[3:]...)
	block["signature"] = "forged"
	reject(apiBody(window))
	block["signature"] = "signed"
	next = apiResponse("end_turn", object{"type": "text", "text": "ok"})
	must(apiBody(window))
	short, _, _ = (contextOptions{operation: "summarize"}).apply(apiBody(window), "")
	second := object{"type": "compaction", "content": "another summary", "signature": "second"}
	next = apiResponse("compaction", second)
	must(short)
	next = apiResponse("end_turn", object{"type": "text", "text": "ok"})
	must(apiBody([]object{msg("assistant", []object{second}), msg("user", "resume")}))
}
func TestOnlyDirectKnownBuildsAreEligible(t *testing.T) {
	p := policy{"api", "compact", model, ""}
	s, _, err := session.Create(t.TempDir()+"/state", t.TempDir(), p.String())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, cmd := range []string{"cargo test", "hc-claude show 1313", "cargo test; cat secrets", "cargo test\ncat file"} {
		body := apiBody([]object{msg("assistant", []object{{"type": "tool_use", "id": "forged", "name": "Bash", "input": object{"command": cmd}}}), msg("user", []object{{"type": "tool_result", "tool_use_id": "forged", "content": strings.Repeat("    Blocking waiting for file lock on build directory\n", 200)}})})
		got, err := prepareRequest(s, p, body)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatalf("unattributed result changed: %v", err)
		}
	}
}

func TestFailureAndPartialStreamReachCallerOnce(t *testing.T) {
	p := policy{"api", "compact", model, ""}
	s, _, err := session.Create(t.TempDir()+"/state", t.TempDir(), p.String())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	stream := "event: message_start\ndata: " + string(apiResponse("tool_use")) + "\n\n"
	status := 429
	n := 0
	body := []byte(`{"type":"error","error":{"type":"rate_limit_error"}}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { n++; w.WriteHeader(status); w.Write(body) }))
	defer ts.Close()
	for i := range 2 {
		var out bytes.Buffer
		err = send(context.Background(), ts.Client(), ts.URL, "fake", "", p, s, apiBody([]object{msg("user", "test")}), &out)
		if err == nil || !bytes.Equal(out.Bytes(), body) || n != i+1 {
			t.Fatalf("delivery %d err=%v body=%q", i, err, out.String())
		}
		status = 200
		body = []byte(stream)
	}
	stats := s.Stats()
	if stats.Attempts != 2 || stats.Failed != 2 || stats.Unmeasured != 2 {
		t.Fatalf("%+v", stats)
	}
	calls, _ := s.KnownCalls()
	if len(calls) != 0 {
		t.Fatal("accepted incomplete call")
	}
}
func TestContextPolicies(t *testing.T) {
	b := apiBody([]object{msg("user", "test")})
	for _, pair := range []struct {
		o      contextOptions
		header string
	}{
		{contextOptions{operation: "clear", threshold: 30000, minClear: 5000, exclude: "Read,Edit"}, "context-management-2025-06-27"},
		{contextOptions{operation: "threshold", threshold: 50000}, "compact-2026-01-12"},
		{contextOptions{operation: "summarize"}, "compact-2026-09-04"},
	} {
		out, h, e := pair.o.apply(b, "other-beta")
		if e != nil || !json.Valid(out) || h != "other-beta,"+pair.header {
			t.Fatalf("%s %s %v", out, h, e)
		}
		if _, _, e := pair.o.apply(out, ""); e == nil {
			t.Fatal("silently replaced existing native policy")
		}
	}
	if _, _, e := (contextOptions{operation: "threshold", threshold: 1}).apply(b, ""); e == nil {
		t.Fatal("invalid native threshold")
	}
}
