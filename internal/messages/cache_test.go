package messages

import (
	"bytes"
	"strings"
	"testing"
)

func TestCachePlacementAndTTL(t *testing.T) {
	b := []byte(`{ "system":[{"type":"text","text":"rules"}], "tools":[{"type":"custom","name":"t","input_schema":{"properties":{"cache_control":{}}}}],"messages":[] }`)
	system, e := CacheRequest(b, "system", "1h")
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(system, []byte(`"text":"rules","cache_control":{"type":"ephemeral","ttl":"1h"}`)) {
		t.Fatal("wrong breakpoint")
	}
	both, e := CacheRequest(system, "auto", "5m")
	if e != nil {
		t.Fatal(e)
	}
	again, e := CacheRequest(both, "auto", "5m")
	if e != nil || !bytes.Equal(both, again) {
		t.Fatal("unstable cache options")
	}
	first, e := CacheRequest(b, "system", "5m")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = CacheRequest(first, "auto", "1h"); e == nil {
		t.Fatal("invalid TTL order accepted")
	}
	blocks := strings.Repeat(`{"type":"text","text":"cached","cache_control":{"type":"ephemeral"}},`, 4)
	full := []byte(`{"system":[` + strings.TrimSuffix(blocks, ",") + `],"messages":[]}`)
	if _, e = CacheRequest(full, "auto", "5m"); e == nil {
		t.Fatal("fifth breakpoint accepted")
	}
	for _, blocks := range []int{19, 20} {
		suffix := strings.TrimSuffix(strings.Repeat(`{"type":"text","text":"x"},`, blocks), ",")
		p := []byte(`{"system":"a","messages":[{"role":"user","content":[` + suffix + `]}]}`)
		got, e := CacheRequest(p, "system", "5m")
		if e != nil || !bytes.Contains(got, []byte(suffix)) {
			t.Fatal("growing suffix changed")
		}
	}
}
func TestNativeToolsRequireExistingCapabilities(t *testing.T) {
	b := []byte(`{"tools":[{"type":"tool_search_tool_regex_20251119","name":"search"},{"type":"code_execution_20260120","name":"code_execution"},{"name":"lookup","input_schema":{}}],"messages":[]}`)
	v, e := ConfigureTools(b, "lookup", "lookup")
	if e != nil || ValidateJSON(v) != nil || !bytes.Contains(v, []byte(`"defer_loading":true,"allowed_callers":["code_execution_20260120"]`)) {
		t.Fatalf("%v: %s", e, v)
	}
	if _, e = ConfigureTools(b, "missing", ""); e == nil {
		t.Fatal("unknown tool accepted")
	}
	if _, e = ConfigureTools([]byte(`{"tools":[{"name":"lookup","input_schema":{}}]}`), "", "lookup"); e == nil {
		t.Fatal("implicitly granted code execution")
	}
}
