package messages

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestPrepareKeepsSurroundingBytes(t *testing.T) {
	body := []byte(`{
 "model": "claude-example", "cache_control": { "type": "ephemeral" },
 "messages": [
  {"role":"assistant","content":[{"type":"tool_use","id":"old","name":"Bash","input":{"command":"old"}}]},
  {"role":"user","content":[{"type":"tool_result","tool_use_id":"old","content":"old original"}]},
  {"role":"assistant","content":[
    {"type":"compaction","content":"native summary"},
    {"type":"redacted_thinking","data":"opaque"},
    {"type":"thinking","thinking":"","signature":"signed"},
    {"type":"tool_use","id":"one","name":"bash","input":{"command":"new ⚙️"}},
    {"type":"server_tool_use","id":"remote","name":"bash","input":{"command":"server"}},
    {"type":"future_block","thing": 1e+499},
    {"type":"tool_use","id":"two","name":"Bash","input":{"command":"other"}},
    {"type":"tool_use","id":"three","name":"Bash","input":{"command":"third"}},
    {"type":"tool_use","id":"four","name":"Read","input":{}}
  ]},
  {"role":"user","content":[
    {"type":"tool_result", "tool_use_id":"two", "is_error":true, "content":"failed"},
    {"type":"tool_result", "tool_use_id":"one", "content" : "raw \u2603", "cache_control":{"type":"ephemeral"}},
    {"type":"tool_result", "tool_use_id":"four", "content":"other name"},
    {"type":"tool_result", "tool_use_id":"three", "content":[{"type":"image","source":{"type":"future"}}]},
    {"type":"text","text":"follow-up"},
    {"type":"future_user_block","payload":"opaque"}
  ]}
 ]
}
`)
	results, err := Results(body)
	if err != nil || len(results) != 2 || results[0].ID != "old" || results[0].Latest ||
		results[1].ID != "one" || !results[1].Latest || results[1].Command != "new ⚙️" || results[1].Text != "raw ☃" {
		t.Fatalf("unexpected results: %#v, %v", results, err)
	}
	projections := map[string]string{"one": "new projection", "old": "old projection", "removed": "past native boundary"}
	got, err := Prepare(body, projections)
	want := strings.ReplaceAll(string(body), `"old original"`, `"old projection"`)
	want = strings.ReplaceAll(want, `"raw \u2603"`, `"new projection"`)
	if err != nil || string(got) != want {
		t.Fatalf("prepare: %s (%v)", got, err)
	}
	if replayed, err := Prepare(got, projections); err != nil || !bytes.Equal(replayed, got) {
		t.Fatalf("replaying a prepared body changed it: %v", err)
	}
}

func TestPrepareRejectsDivergentDecisions(t *testing.T) {
	const call = `{"type":"tool_use","id":"id","name":"Bash","input":{"command":"make"}}`
	const result = `{"type":"tool_result","tool_use_id":"id","content":"original"}`
	makeBody := func(call, result string) []byte {
		return []byte(fmt.Sprintf(`{"messages":[{"role":"assistant","content":[%s]},{"role":"user","content":[%s]}]}`, call, result))
	}
	for name, body := range map[string][]byte{
		"duplicate result":     makeBody(call, result+","+result),
		"duplicate calls":      makeBody(call+","+call, result),
		"missing result":       makeBody(call, ""),
		"foreign result":       makeBody(call, strings.Replace(result, `"id"`, `"another"`, 1)),
		"server tool":          makeBody(strings.Replace(call, "tool_use", "server_tool_use", 1), result),
		"unknown output shape": makeBody(call, strings.Replace(result, `"content"`, `"new_status":true,"content"`, 1)),
		"after user text":      makeBody(call, `{"type":"text","text":"first"},`+result),
		"open parallel group":  makeBody(call+","+strings.Replace(call, `"id":"id"`, `"id":"second"`, 1), result),
		"duplicate JSON keys":  makeBody(call, strings.Replace(result, `"content"`, `"content":"other","\u0063ontent"`, 1)),
		"programmatic caller":  makeBody(strings.Replace(call, `"input"`, `"caller":{"type":"code_execution","tool_id":"remote"},"input"`, 1), result),
		"unknown caller":       makeBody(strings.Replace(call, `"input"`, `"caller":{"type":"future"},"input"`, 1), result),
		"background Bash":      makeBody(strings.Replace(call, `"command"`, `"run_in_background":true,"command"`, 1), result),
		"unknown Bash input":   makeBody(strings.Replace(call, `"command"`, `"control":true,"command"`, 1), result),
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := Prepare(body, map[string]string{"id": "projected"}); got != nil || err == nil {
				t.Fatalf("unexpected prepare: %s (%v)", got, err)
			}
		})
	}
	original := makeBody(call, result)
	if got, err := Prepare(original, nil); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("pass-through changed JSON: %v", err)
	}
	direct := makeBody(`{"type":"tool_use","id":"id","name":"Bash","caller":{"type":"direct"},"input":{"command":"make","description":"Build","timeout":5000,"run_in_background":false}}`, result)
	if got, err := Results(direct); err != nil || len(got) != 1 || !got[0].Latest {
		t.Fatalf("direct Bash was ineligible: %v (%v)", got, err)
	}
}

func TestCallSignaturesAcrossJSONAndSSE(t *testing.T) {
	const call = `{"type":"tool_use","id":"one","name":"Bash","input":{"command":"printf hi","timeout":9999999999999999999}}`
	body := []byte(`{"type":"message","role":"assistant","model":"claude-test","stop_reason":"tool_use","content":[` + call + `,{"type":"server_tool_use","id":"remote","name":"bash","input":{}}]}`)
	baseline, err := CallSignatures(body)
	if err != nil || len(baseline) != 1 || baseline["one"] == "" {
		t.Fatalf("bad JSON calls: %v (%v)", baseline, err)
	}
	events := []string{
		`{"type":"message_start","message":{"type":"message","role":"assistant","model":"claude-test","content":[],"stop_reason":null}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"server_tool_use","id":"remote","name":"bash","input":{}}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"one","name":"Bash","input":{}}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"timeout\":9999999999999999999,"}}`,
		`{"type":"ping"}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"command\":\"printf hi\"}"}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"message_delta","delta":{"stop_reason":null}}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
		`{"type":"message_stop"}`,
	}
	var stream strings.Builder
	for _, event := range events {
		kind := strings.Split(event, `"`)[3]
		fmt.Fprintf(&stream, "event: %s\r\ndata: %s\r\n\r\n", kind, event)
	}
	if got, err := Calls([]byte(stream.String())); err != nil || !reflect.DeepEqual(got, map[string]string{"one": "Bash"}) {
		t.Fatalf("bad SSE calls: %v (%v)", got, err)
	}
	if got, err := CallSignatures([]byte(stream.String())); err != nil || !reflect.DeepEqual(got, baseline) {
		t.Fatalf("SSE/JSON signatures differ: %v != %v (%v)", got, baseline, err)
	}
	for _, response := range [][]byte{body, []byte(stream.String())} {
		if got, err := CallSignaturesForModel(response, "claude-test"); err != nil || !reflect.DeepEqual(got, baseline) {
			t.Fatalf("model-scoped signatures differ: %v != %v (%v)", got, baseline, err)
		}
		if got, err := CallSignaturesForModel(response, "claude-alias"); err != nil || len(got) != 0 {
			t.Fatalf("trusted calls from a different resolved model: %v (%v)", got, err)
		}
	}
	for _, invalid := range []string{
		strings.TrimSuffix(stream.String(), "\r\n"),
		strings.Replace(stream.String(), `"index":2`, `"index":99`, 1),
		strings.Replace(stream.String(), `"id":"remote"`, `"id":"one"`, 1),
		strings.Replace(stream.String(), `"type":"message_stop"`, `"type":"error"`, 1),
	} {
		if got, err := Calls([]byte(invalid)); len(got) != 0 || err == nil {
			t.Fatalf("accepted corrupt stream: %v (%v)", got, err)
		}
	}
	for _, reason := range []string{"max_tokens", "pause_turn", "end_turn", "compaction"} {
		native := strings.Replace(string(body), `"stop_reason":"tool_use"`, `"stop_reason":"`+reason+`"`, 1)
		if got, err := Calls([]byte(native)); len(got) != 0 || err != nil {
			t.Fatalf("trusted calls with %s stop: %v (%v)", reason, got, err)
		}
	}
	request := []byte(`{"messages":[{"role":"assistant","content":[` + call + `]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"one","content":"original"}]}]}`)
	if got, err := Results(request); err != nil || len(got) != 1 || got[0].Signature != baseline["one"] {
		t.Fatalf("request call signature differs: %v (%v)", got, err)
	}
	forged := bytes.Replace(request, []byte("printf hi"), []byte("printf another"), 1)
	if got, err := Results(forged); err != nil || len(got) != 1 || got[0].Signature == baseline["one"] {
		t.Fatalf("changed command kept original signature: %v (%v)", got, err)
	}
}

func TestNativeCompactionBoundaryAndPrefix(t *testing.T) {
	const block = `{"type":"compaction","content":"summary ☃","signature":"signed"}`
	const start = `{"type":"message_start","message":{"type":"message","role":"assistant","model":"claude-test","content":[]}}`
	const stop = "data: {\"type\":\"message_stop\"}\n\n"
	makeResponse := func(block string) []byte {
		return []byte(`{"type":"message","role":"assistant","model":"claude-test","stop_reason":"compaction","content":[` + block + `]}`)
	}
	makeRequest := func(block string) []byte {
		return []byte(`{"messages":[{"role":"assistant","content":[` + block + `]},
		{"role":"user","content":[{"type":"text","text":"retained","cache_control":{"type":"ephemeral"}}]}]}`)
	}
	stream := fmt.Sprintf("data: %s\n\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":%s}\n\n"+
		"data: {\"type\":\"content_block_stop\",\"index\":0}\n\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"compaction\"}}\n\n%s", start, block, stop)
	expected, err := ResponseBoundaryForModel(makeResponse(block), "claude-test")
	if err != nil || expected == "" {
		t.Fatalf("unrecognized signed summary: %s (%v)", expected, err)
	}
	if got, err := ResponseBoundary([]byte(stream)); err != nil || got != expected {
		t.Fatalf("streamed boundary differs: %s != %s (%v)", got, expected, err)
	}
	if got, err := ResponseBoundaryForModel([]byte(stream), "claude-alias"); err != nil || got != "" {
		t.Fatalf("trusted boundary from a different resolved model: %s (%v)", got, err)
	}
	if got, err := ResponseBoundary([]byte(strings.TrimSuffix(stream, stop))); err == nil || got != "" {
		t.Fatalf("trusted interrupted stream: %s (%v)", got, err)
	}
	if got, err := ResponseBoundary(makeResponse(`{"type":"compaction","content":"threshold"}`)); err != nil || got != "" {
		t.Fatalf("trusted unsigned threshold boundary: %s (%v)", got, err)
	}
	if got, err := ResponseBoundary(makeResponse(block + `,{"type":"text","text":"additional"}`)); err != nil || got != "" {
		t.Fatalf("trusted mixed compaction response: %s (%v)", got, err)
	}
	prompt := makeRequest(block)
	alternate := bytes.Replace(prompt, []byte(block), []byte(`{ "signature":"signed", "content":"summary \u2603", "type":"compaction" }`), 1)
	for _, request := range [][]byte{prompt, alternate, bytes.Replace(prompt, []byte("assistant"), []byte("user"), 1)} {
		if got, err := Boundary(request); err != nil || got != expected {
			t.Fatalf("request boundary differs: %s != %s (%v)", got, expected, err)
		}
	}
	prefix, err := Prefix(prompt)
	if err != nil || len(prefix) != 2 {
		t.Fatalf("bad first prefix: %v (%v)", prefix, err)
	}
	if got, err := Prefix(alternate); err != nil || !reflect.DeepEqual(got, prefix) {
		t.Fatalf("formatting changed prefix: %v (%v)", got, err)
	}
	if got, err := Prefix(bytes.Replace(prompt, []byte("ephemeral"), []byte("other"), 1)); err != nil ||
		len(got) != 2 || got[0] != prefix[0] || got[1] == prefix[1] {
		t.Fatalf("cache marker change untracked: %v (%v)", got, err)
	}
	second := strings.Replace(block, "signature", "signature", 1)
	second = strings.Replace(second, `"signed"`, `"second"`, 1)
	next, err := ResponseBoundary(makeResponse(second))
	if err != nil || next == "" || next == expected {
		t.Fatalf("bad repeat compaction: %s (%v)", next, err)
	}
	if got, err := Boundary(makeRequest(second)); err != nil || got != next {
		t.Fatalf("second boundary lacks provenance: %s (%v)", got, err)
	}
	if got, err := Boundary(makeRequest(second + "," + block)); err != nil || got != "" {
		t.Fatalf("authorized duplicate boundary: %s (%v)", got, err)
	}
}

func TestValidateJSON(t *testing.T) {
	for _, valid := range []string{`{ "key": "\ud83d\ude00" }`, `{"�": "\ufffd", "literal": "\\ud800"}`} {
		if err := ValidateJSON([]byte(valid)); err != nil {
			t.Errorf("rejected valid JSON %q: %v", valid, err)
		}
	}
	for _, invalid := range []string{`{"key":"\ud800"}`, `{"\udfff":"value"}`, `{"key":[],"\u006bey":{}}`, "{} {}", "{\"key\":\"\xff\"}"} {
		if err := ValidateJSON([]byte(invalid)); err == nil {
			t.Errorf("accepted invalid JSON %q", invalid)
		}
	}
}
