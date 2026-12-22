package proxy

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"hypercompact/internal/domain/compact"
	"hypercompact/internal/domain/session"
)

type stubStore struct {
	stats session.Stats
}

func (s *stubStore) HasTransformed() bool                                        { return false }
func (s *stubStore) VerifyPersisted() error                                      { return nil }
func (s *stubStore) Views() (map[string]string, error)                           { return nil, nil }
func (s *stubStore) KnownCalls() (map[string]string, error)                      { return nil, nil }
func (s *stubStore) Project(id, original string) (string, error)                 { return original, nil }
func (s *stubStore) ProjectBatch(m map[string]string) (map[string]string, error) { return m, nil }
func (s *stubStore) HasDecision(string) (bool, error)                            { return false, nil }
func (s *stubStore) CheckHistory([]string, string, string) error                 { return nil }
func (s *stubStore) AdvanceHistory([]string, string, string) error               { return nil }
func (s *stubStore) RememberCompactedWindow([]string) error                      { return nil }
func (s *stubStore) RememberBoundary(string, []string) error                     { return nil }
func (s *stubStore) RecordCalls(map[string]string) error                         { return nil }
func (s *stubStore) UpdateStats(update func(*session.Stats)) error               { update(&s.stats); return nil }

func i64(v int64) *int64 { return &v }

func usageResp(in, cached int64, boundary string) ParsedResponse {
	return ParsedResponse{
		Status:             "completed",
		CompactionBoundary: boundary,
		UsagePresent:       true,
		Usage: Usage{
			InputTokens:       i64(in),
			CachedInputTokens: i64(cached),
			TotalTokens:       i64(in + 50),
			OutputTokens:      i64(50),
		},
	}
}

func TestRecordResponseCacheHitAndBustAlerts(t *testing.T) {
	store := &stubStore{}
	coord := New(store, nil, "compact", "gpt-6.2-sol")

	// Turn 1: cold write (0/2000), Turn 2: warm (1600/2000 = 80%), Turn 3: warm (1700/2000 = 85%)
	coord.RecordResponse(false, usageResp(2000, 0, ""))
	coord.RecordResponse(false, usageResp(2000, 1600, ""))
	coord.RecordResponse(false, usageResp(2000, 1700, ""))

	if store.stats.CacheBustAlerts != 0 {
		t.Fatalf("expected 0 cache bust alerts on warm progression, got %d", store.stats.CacheBustAlerts)
	}
	wantRatio := 3300.0 / 6000.0
	if math.Abs(store.stats.CacheHitRatio-wantRatio) > 1e-9 {
		t.Fatalf("expected CacheHitRatio %.6f, got %.6f", wantRatio, store.stats.CacheHitRatio)
	}

	// Turn 4: unexpected cache bust (85% -> 0% on 2000 tokens)
	coord.RecordResponse(false, usageResp(2000, 0, ""))
	if store.stats.CacheBustAlerts != 1 {
		t.Fatalf("expected 1 cache bust alert after sudden drop, got %d", store.stats.CacheBustAlerts)
	}
}

func TestRecordResponseIgnoresPostCompactionColdTurn(t *testing.T) {
	store := &stubStore{}
	coord := New(store, nil, "compact", "gpt-6.2-sol")

	coord.RecordResponse(false, usageResp(2000, 1800, ""))
	// Intentional compaction boundary resets cache baseline without alerting on the next cold turn
	coord.RecordResponse(false, usageResp(2000, 1800, "cmp_1"))
	coord.RecordResponse(false, usageResp(2000, 0, ""))

	if store.stats.CacheBustAlerts != 0 {
		t.Fatalf("expected 0 cache bust alerts after intentional compaction, got %d", store.stats.CacheBustAlerts)
	}
}

type stubCodec struct {
	info RequestInfo
}

func (c *stubCodec) ValidateJSON([]byte) error                             { return nil }
func (c *stubCodec) Inspect([]byte) (RequestInfo, error)                   { return c.info, nil }
func (c *stubCodec) Prepare(b []byte, _ map[string]string) ([]byte, error) { return b, nil }
func (c *stubCodec) Prefix([]byte) ([]string, error)                       { return []string{"h1"}, nil }
func (c *stubCodec) PolicyDigest([]byte) (string, error)                   { return "pol", nil }

func TestRecordResponsePrefixBelowFloorWarnings(t *testing.T) {
	store := &stubStore{}
	coord := New(store, nil, "compact", "gpt-6.2-sol")

	// Cold turn below 1024 tokens -> warns.
	coord.RecordResponse(false, usageResp(512, 0, ""))
	// Cold turn at 1024 tokens -> does not warn.
	coord.RecordResponse(false, usageResp(1024, 0, ""))
	// Warm turn below 1024 tokens -> does not warn.
	coord.RecordResponse(false, usageResp(512, 256, ""))

	if store.stats.PrefixBelowFloorWarnings != 1 {
		t.Fatalf("expected 1 PrefixBelowFloorWarnings, got %d", store.stats.PrefixBelowFloorWarnings)
	}
}

func TestPrepareOutboundToolBurstLookbackWarnings(t *testing.T) {
	store := &stubStore{}
	codec := &stubCodec{info: RequestInfo{
		Model:         "gpt-6.2-sol",
		HasInputArray: true,
		Results:       make([]Result, 20),
	}}
	coord := New(store, codec, "compact", "gpt-6.2-sol")

	// 20 results -> no warning.
	if _, fk, _, _ := coord.PrepareOutbound(false, []byte(`{"model":"gpt-6.2-sol"}`)); fk != 0 {
		t.Fatalf("unexpected failure kind %d", fk)
	}
	if store.stats.ToolBurstLookbackWarnings != 0 {
		t.Fatalf("expected 0 ToolBurstLookbackWarnings at 20 results, got %d", store.stats.ToolBurstLookbackWarnings)
	}

	// 21 results with compaction boundary -> no warning.
	codec.info.Results = make([]Result, 21)
	codec.info.CompactionBoundary = "cmp_1"
	if _, fk, _, _ := coord.PrepareOutbound(false, []byte(`{"model":"gpt-6.2-sol"}`)); fk != 0 {
		t.Fatalf("unexpected failure kind %d", fk)
	}
	if store.stats.ToolBurstLookbackWarnings != 0 {
		t.Fatalf("expected 0 ToolBurstLookbackWarnings with compaction boundary, got %d", store.stats.ToolBurstLookbackWarnings)
	}

	// 21 results without compaction boundary -> warns.
	codec.info.CompactionBoundary = ""
	if _, fk, _, _ := coord.PrepareOutbound(false, []byte(`{"model":"gpt-6.2-sol"}`)); fk != 0 {
		t.Fatalf("unexpected failure kind %d", fk)
	}
	if store.stats.ToolBurstLookbackWarnings != 1 {
		t.Fatalf("expected 1 ToolBurstLookbackWarnings, got %d", store.stats.ToolBurstLookbackWarnings)
	}
}

func TestPrepareOutboundConfigFlipWarnings(t *testing.T) {
	store := &stubStore{}
	codec := &stubCodec{info: RequestInfo{
		Model:         "gpt-6.2-sol",
		HasInputArray: true,
	}}
	coord := New(store, codec, "compact", "gpt-6.2-sol")

	// Turn 1: pins reasoning.effort=medium, text.format.type=text.
	_, fk, _, _ := coord.PrepareOutbound(false, []byte(`{"model":"gpt-6.2-sol","reasoning":{"effort":"medium"},"text":{"format":{"type":"text"}}}`))
	if fk != 0 {
		t.Fatalf("unexpected failure kind %d", fk)
	}
	// Turn 2: same config -> no warning.
	_, fk, _, _ = coord.PrepareOutbound(false, []byte(`{"model":"gpt-6.2-sol","reasoning":{"effort":"medium"},"text":{"format":{"type":"text"}}}`))
	if fk != 0 {
		t.Fatalf("unexpected failure kind %d", fk)
	}
	if store.stats.ConfigFlipWarnings != 0 {
		t.Fatalf("expected 0 ConfigFlipWarnings, got %d", store.stats.ConfigFlipWarnings)
	}

	// Turn 3: flip reasoning.effort to high without compaction boundary -> warns.
	_, fk, _, _ = coord.PrepareOutbound(false, []byte(`{"model":"gpt-6.2-sol","reasoning":{"effort":"high"},"text":{"format":{"type":"text"}}}`))
	if fk != 0 {
		t.Fatalf("unexpected failure kind %d", fk)
	}
	if store.stats.ConfigFlipWarnings != 1 {
		t.Fatalf("expected 1 ConfigFlipWarnings after reasoning flip, got %d", store.stats.ConfigFlipWarnings)
	}

	// Turn 4: flip text.format.type to json_schema WITH compaction boundary -> no new warning.
	codec.info.CompactionBoundary = "cmp_1"
	_, fk, _, _ = coord.PrepareOutbound(false, []byte(`{"model":"gpt-6.2-sol","reasoning":{"effort":"high"},"text":{"format":{"type":"json_schema"}}}`))
	if fk != 0 {
		t.Fatalf("unexpected failure kind %d", fk)
	}
	if store.stats.ConfigFlipWarnings != 1 {
		t.Fatalf("expected still 1 ConfigFlipWarnings when compaction boundary present, got %d", store.stats.ConfigFlipWarnings)
	}
}

// digestStore records the policy digest handed to CheckHistory.
type digestStore struct {
	stubStore
	pols []string
}

func (s *digestStore) CheckHistory(_ []string, _ string, pol string) error {
	s.pols = append(s.pols, pol)
	return nil
}

// policyCodec digests everything except `tools`, like the real PolicyDigest.
type policyCodec struct{ stubCodec }

func (c *policyCodec) PolicyDigest(b []byte) (string, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return "", err
	}
	delete(m, "tools")
	out, _ := json.Marshal(m)
	return fmt.Sprintf("%x", sha256.Sum256(out)), nil
}

func TestPrepareOutboundToolsChangeWarnings(t *testing.T) {
	store := &digestStore{}
	codec := &policyCodec{stubCodec{info: RequestInfo{Model: "gpt-6.2-sol", HasInputArray: true}}}
	coord := New(store, codec, "compact", "gpt-6.2-sol")
	send := func(tools string) {
		t.Helper()
		body := `{"model":"gpt-6.2-sol","tools":` + tools + `}`
		if _, fk, _, _ := coord.PrepareOutbound(false, []byte(body)); fk != 0 {
			t.Fatalf("unexpected failure kind %d", fk)
		}
	}
	warns := func() int64 { return store.stats.ToolsChangeWarnings }

	send(`[{"name":"a"}]`)
	send(`[{"name":"a"}]`)
	if warns() != 0 {
		t.Fatalf("identical tools: want 0 warnings, got %d", warns())
	}
	send(`[{"name":"a"},{"name":"b"}]`)
	if warns() != 1 {
		t.Fatalf("changed tools: want 1 warning, got %d", warns())
	}
	// Change with compaction boundary: re-pins, no warning.
	codec.info.CompactionBoundary = "cmp_1"
	send(`[{"name":"c"}]`)
	if warns() != 1 {
		t.Fatalf("change with boundary: want still 1, got %d", warns())
	}
	// The compaction item stays in later requests: changes still count.
	send(`[{"name":"d","type":"function"}]`)
	if warns() != 2 {
		t.Fatalf("change under the same boundary: want 2, got %d", warns())
	}
	send(`[{"type":"function","name":"d"}]`)
	if warns() != 2 {
		t.Fatalf("reordered keys: want still 2, got %d", warns())
	}
	codec.info.CompactionBoundary = ""
	send(`[{"name":"d","type":"function"}]`)
	if warns() != 2 {
		t.Fatalf("after re-pin: want still 2, got %d", warns())
	}
	for _, p := range store.pols[1:] {
		if p != store.pols[0] {
			t.Fatalf("PolicyDigest changed with tools: %q vs %q", p, store.pols[0])
		}
	}
}

func TestStatsWithoutToolsChangeFieldLoads(t *testing.T) {
	var st session.Stats
	if err := json.Unmarshal([]byte(`{"config_flip_warnings":2}`), &st); err != nil {
		t.Fatal(err)
	}
	if st.ToolsChangeWarnings != 0 || st.ConfigFlipWarnings != 2 {
		t.Fatalf("unexpected stats %+v", st)
	}
	b, _ := json.Marshal(session.Stats{})
	if strings.Contains(string(b), "tools_change_warnings") {
		t.Fatalf("zero value must be omitted: %s", b)
	}
}

func TestUnmeasuredNeverNegative(t *testing.T) {
	store := &stubStore{}
	coord := New(store, nil, "compact", "gpt-6.2-sol")
	coord.RecordResponse(false, usageResp(2000, 0, ""))
	if store.stats.Unmeasured < 0 {
		t.Fatalf("Unmeasured went negative: %d", store.stats.Unmeasured)
	}
}

type manyCodec struct {
	Codec
	ids []string
}

func (c *manyCodec) Inspect([]byte) (RequestInfo, error) {
	r := make([]Result, len(c.ids))
	for i, id := range c.ids {
		r[i] = Result{CallID: id, EligibleShell: true, Body: "x"}
	}
	return RequestInfo{Results: r}, nil
}

func TestObserveSeenResetsAtCap(t *testing.T) {
	store := &stubStore{}
	c := NewWithRouter(store, nil, "observe", "m", false, compact.CostPolicy{})
	ids := make([]string, maxObserveSeen)
	for i := range ids {
		ids[i] = fmt.Sprint("c", i)
	}
	c.codec = &manyCodec{ids: ids}
	c.PrepareOutbound(false, nil)
	if len(c.observeSeen) != maxObserveSeen || store.stats.EligibleOutputs != maxObserveSeen {
		t.Fatalf("seen %d eligible %d", len(c.observeSeen), store.stats.EligibleOutputs)
	}
	c.codec = &manyCodec{ids: []string{"new"}}
	c.PrepareOutbound(false, nil)
	if len(c.observeSeen) != 1 || !c.observeSeen["new"] {
		t.Fatalf("map not reset: %d entries", len(c.observeSeen))
	}
}

// A response without a cached figure must not pull the hit ratio down.
func TestCacheHitRatioIgnoresUnreportedTurns(t *testing.T) {
	store := &stubStore{}
	coord := New(store, nil, "compact", "gpt-6.2-sol")
	coord.RecordResponse(false, usageResp(2000, 1000, ""))
	r := usageResp(2000, 0, "")
	r.Usage.CachedInputTokens = nil
	coord.RecordResponse(false, r)
	if math.Abs(store.stats.CacheHitRatio-0.5) > 1e-9 {
		t.Fatalf("expected 0.5, got %.6f", store.stats.CacheHitRatio)
	}
}

// State from before cache_reported_input_tokens existed keeps a sane ratio after the first new turn.
func TestCacheHitRatioUpgradeSeedsDenominator(t *testing.T) {
	store := &stubStore{}
	store.stats.InputTokens, store.stats.CachedInputTokens = 4000, 2000
	coord := New(store, nil, "compact", "gpt-6.2-sol")
	coord.RecordResponse(false, usageResp(2000, 1000, ""))
	if math.Abs(store.stats.CacheHitRatio-0.5) > 1e-9 {
		t.Fatalf("expected 0.5, got %.6f", store.stats.CacheHitRatio)
	}
}
