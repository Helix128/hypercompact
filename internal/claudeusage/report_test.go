package claudeusage

import (
	"encoding/json"
	"math"
	"testing"
)

func TestReportIterationsCountCompactionOnce(t *testing.T) {
	raw := []byte(`{"model":"claude-opus-5-5","usage":{"input_tokens":23000,"output_tokens":1000,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"iterations":[{"type":"compaction","input_tokens":180000,"output_tokens":3500,"cache_read_input_tokens":0,"cache_creation_input_tokens":0},{"type":"message","input_tokens":23000,"output_tokens":1000,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}]}}`)
	v, err := Report(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := v.(ReportResult)
	if r.Usage.Input == nil || *r.Usage.Input != 203000 || r.Usage.Output == nil || *r.Usage.Output != 4500 {
		t.Fatalf("wrong iteration totals: %+v", r.Usage)
	}
	if r.UsageSource != "iterations" {
		t.Fatalf("usage source = %q", r.UsageSource)
	}
	if r.CostUSD == nil {
		t.Fatal("expected cost with complete usage")
	}
}

func TestReportCacheTTLAndUnknownVersusZero(t *testing.T) {
	withTTL, err := Report([]byte(`{"model":"claude-sonnet-5-5","usage":{"input_tokens":1000,"output_tokens":100,"cache_read_input_tokens":1000,"cache_creation_input_tokens":3000,"cache_creation":{"ephemeral_5m_input_tokens":1000,"ephemeral_1h_input_tokens":2000}}}`))
	if err != nil {
		t.Fatal(err)
	}
	r := withTTL.(ReportResult)
	if r.CostUSD == nil {
		t.Fatal("expected TTL-priced cost")
	}
	want := (1000*2 + 1000*2*.05 + 1000*2*1.25 + 2000*2*2 + 100*10) / 1_000_000.0
	if math.Abs(*r.CostUSD-want) > 1e-12 {
		t.Fatalf("cost %g, want %g", *r.CostUSD, want)
	}

	absent, err := Report([]byte(`{"model":"claude-sonnet-5-5","usage":{"input_tokens":0,"output_tokens":0}}`))
	if err != nil {
		t.Fatal(err)
	}
	a := absent.(ReportResult)
	if a.Usage.Input == nil || *a.Usage.Input != 0 || a.Usage.CacheRead != nil {
		t.Fatalf("absent and zero collapsed: %+v", a.Usage)
	}
	if a.CostUSD != nil {
		t.Fatal("incomplete usage should not have a cost")
	}
}

func TestReportHaikuLongInputPricesWholePrompt(t *testing.T) {
	raw := []byte(`{"model":"claude-haiku-5-5","usage":{"input_tokens":100001,"output_tokens":100,"cache_read_input_tokens":1000,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}}}`)
	v, err := Report(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := v.(ReportResult)
	if r.CostUSD == nil {
		t.Fatal("expected cost")
	}
	want := (100001*.5 + 1000*.5*.1 + 100*2.5) / 1_000_000.0
	if math.Abs(*r.CostUSD-want) > 1e-12 {
		t.Fatalf("cost %g, want %g", *r.CostUSD, want)
	}
}

func TestReportPartialSSEAndIterationUsage(t *testing.T) {
	sse := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-haiku-4-5-20251001\",\"usage\":{\"input_tokens\":700,\"cache_read_input_tokens\":0,\"cache_creation_input_tokens\":0}}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":12,\"iterations\":[{\"type\":\"compaction\",\"input_tokens\":500,\"output_tokens\":3},{\"type\":\"message\",\"input_tokens\":200,\"output_tokens\":12}]}}\n\n"
	v, err := Report([]byte(sse))
	if err != nil {
		t.Fatal(err)
	}
	r := v.(ReportResult)
	if !r.Partial || r.UsageSource != "iterations" {
		t.Fatalf("partial/source = %v/%s", r.Partial, r.UsageSource)
	}
	if r.Model != "claude-haiku-4-5-20251001" || r.Profile != "claude-haiku-4-5-20251001" {
		t.Fatalf("model profile = %q / %q", r.Model, r.Profile)
	}
	if r.Usage.Input == nil || *r.Usage.Input != 700 || r.Usage.Output == nil || *r.Usage.Output != 15 {
		t.Fatalf("wrong stream counts: %+v", r.Usage)
	}
	if r.CostUSD != nil {
		t.Fatal("iterations omit cache counters; cost must remain unknown")
	}
}

func TestProfileModelsAndDates(t *testing.T) {
	for _, model := range []string{"Claude Opus 5.5", "claude-opus-5-5-20261201", "claude-haiku-4-5-20251001"} {
		v, err := Profile(model)
		if err != nil {
			t.Fatalf("Profile(%q): %v", model, err)
		}
		var p ProfileData
		b, _ := json.Marshal(v)
		if err := json.Unmarshal(b, &p); err != nil {
			t.Fatal(err)
		}
		if p.SnapshotDate != "2026-12-01" {
			t.Fatalf("snapshot date = %q", p.SnapshotDate)
		}
	}
	if _, err := Profile("unknown"); err == nil {
		t.Fatal("expected unknown model error")
	}
}
