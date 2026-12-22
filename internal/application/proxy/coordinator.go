package proxy

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"

	"hypercompact/internal/domain/compact"
	"hypercompact/internal/domain/session"
	"hypercompact/internal/domain/trajectory"
)

// RoutedStore is an optional Store capability for cost-policy-driven projection.
type RoutedStore interface {
	ProjectBatchRoutedWithPolicy(inputs map[string]string, kind string, policy compact.CostPolicy) (map[string]string, error)
}

// StatsStore is an optional Store capability for reading local store access telemetry.
type StatsStore interface {
	Stats() session.Stats
}

// Store supplies the projection, history and metrics for one relay session.
type Store interface {
	HasTransformed() bool
	VerifyPersisted() error
	Views() (map[string]string, error)
	KnownCalls() (map[string]string, error)
	Project(id, original string) (string, error)
	ProjectBatch(inputs map[string]string) (map[string]string, error)
	HasDecision(id string) (bool, error)
	CheckHistory(items []string, boundary, policy string) error
	AdvanceHistory(items []string, boundary, policy string) error
	RememberCompactedWindow(window []string) error
	RememberBoundary(boundary string, tail []string) error
	RecordCalls(calls map[string]string) error
	UpdateStats(update func(*session.Stats)) error
}

type FailureKind uint8

const (
	BadRequest FailureKind = iota + 1
	Conflict
)

type Coordinator struct {
	store       Store
	codec       Codec
	mode        string
	pinnedModel string
	router      bool
	costPolicy  compact.CostPolicy

	sessionMu         sync.Mutex
	observeSeen       map[string]bool
	lastCacheRatio    float64
	hasCacheBaseline  bool
	skipNextBustCheck bool
	pinnedConfig      string
	pinnedTools       string
	toolsPinned       bool
	guardBoundary     string
	lastPressurePlan  trajectory.PressurePlan
}

func New(store Store, codec Codec, mode, model string) *Coordinator {
	return NewWithRouter(store, codec, mode, model, false, compact.CostPolicy{})
}

// NewWithRouter creates a Coordinator with optional cost-aware router and
// pressure/checkpoint coordination enabled (opt-in only).
func NewWithRouter(store Store, codec Codec, mode, model string, router bool, costPolicy compact.CostPolicy) *Coordinator {
	if router && len(costPolicy.Approved) == 0 {
		costPolicy = compact.DefaultCostPolicy()
	}
	return &Coordinator{
		store:       store,
		codec:       codec,
		mode:        mode,
		pinnedModel: model,
		router:      router,
		costPolicy:  costPolicy,
		observeSeen: make(map[string]bool),
	}
}

// PressureTelemetry returns provider prefix cache metrics separately from local store access metrics.
func (r *Coordinator) PressureTelemetry() (trajectory.ProviderPrefixMetrics, trajectory.LocalStoreMetrics, trajectory.PressurePlan) {
	r.sessionMu.Lock()
	defer r.sessionMu.Unlock()
	var local trajectory.LocalStoreMetrics
	if ss, ok := r.store.(StatsStore); ok {
		st := ss.Stats()
		local = trajectory.LocalStoreMetrics{
			Reads:        int(st.LocalStoreReads),
			Hits:         int(st.LocalStoreHits),
			BytesScanned: st.LocalStoreBytesScanned,
		}
	}
	return r.lastPressurePlan.ProviderMetrics, local, r.lastPressurePlan
}

const maxObserveSeen = 100000

func (r *Coordinator) RejectOversizedRequest() bool {
	return r.mode == "compact" && r.store.HasTransformed()
}

func (r *Coordinator) StartAttempt() {
	_ = r.store.UpdateStats(func(v *session.Stats) {
		v.Attempts++
		v.Unmeasured++
	})
}

func (r *Coordinator) FinishAttempt(elapsed int64, failed bool) {
	_ = r.store.UpdateStats(func(v *session.Stats) {
		v.TotalLatencyMs += elapsed
		if failed {
			v.Failed++
		}
	})
}

func (r *Coordinator) PrepareOutbound(compactEndpoint bool, body []byte) ([]byte, FailureKind, string, string) {
	r.sessionMu.Lock()
	defer r.sessionMu.Unlock()

	if r.mode == "observe" {
		if info, err := r.codec.Inspect(body); err == nil {
			var newlyEligible, before int64
			for _, res := range info.Results {
				if len(r.observeSeen) >= maxObserveSeen {
					// ponytail: reset instead of LRU; worst case a call is counted twice.
					r.observeSeen = make(map[string]bool)
				}
				if res.EligibleShell && !r.observeSeen[res.CallID] {
					r.observeSeen[res.CallID] = true
					newlyEligible++
					before += int64(len(res.Body))
				}
			}
			if newlyEligible > 0 {
				_ = r.store.UpdateStats(func(v *session.Stats) {
					v.EligibleOutputs += newlyEligible
					v.BeforeBytes += before
					v.AfterBytes += before
				})
			}
			if !compactEndpoint {
				r.checkOutboundCacheGuards(body, info)
			}
		}
		return body, 0, "", ""
	}

	if r.store.HasTransformed() {
		if err := r.store.VerifyPersisted(); err != nil {
			return nil, Conflict, "session_state_lost", err.Error()
		}
	}
	if err := r.codec.ValidateJSON(body); err != nil {
		return nil, BadRequest, "invalid_json", err.Error()
	}
	info, err := r.codec.Inspect(body)
	if err != nil {
		return nil, BadRequest, "invalid_request", err.Error()
	}
	if r.pinnedModel != "" && info.Model != "" && info.Model != r.pinnedModel {
		return nil, Conflict, "model_mismatch", "request model differs from pinned session model"
	}
	if info.PreviousResponseID != "" {
		if r.store.HasTransformed() {
			return nil, Conflict, "unsupported_stateful_history", "previous_response_id cannot be used after local compaction"
		}
		if !compactEndpoint {
			r.checkOutboundCacheGuards(body, info)
		}
		return body, 0, "", ""
	}

	views, err := r.store.Views()
	if err != nil {
		return nil, Conflict, "session_integrity", err.Error()
	}
	known, err := r.store.KnownCalls()
	if err != nil {
		return nil, Conflict, "session_integrity", err.Error()
	}
	for _, cid := range info.OrphanMarkers {
		if views[cid] == "" {
			return nil, Conflict, "missing_projection_state", "transformed session is missing stored projection for " + cid
		}
	}

	existing := make(map[string]string)
	for _, res := range info.Results {
		view, projected := views[res.CallID]
		if !projected {
			continue
		}
		if known[res.CallID] != res.CallSignature || !res.EligibleShell {
			return nil, Conflict, "session_diverged", session.ErrDiverged.Error()
		}
		if _, err := r.store.Project(res.CallID, res.Body); err != nil {
			return nil, Conflict, "session_diverged", err.Error()
		}
		existing[res.CallID] = res.Prefix + view
	}

	priorBody, err := r.codec.Prepare(body, existing)
	if err != nil {
		return nil, Conflict, "session_diverged", err.Error()
	}
	if compactEndpoint {
		return priorBody, 0, "", ""
	}
	if !info.HasInputArray {
		r.checkOutboundCacheGuards(priorBody, info)
		return priorBody, 0, "", ""
	}

	items, err := r.codec.Prefix(priorBody)
	if err != nil {
		return nil, BadRequest, "invalid_input", err.Error()
	}
	pol, err := r.codec.PolicyDigest(priorBody)
	if err != nil {
		return nil, BadRequest, "invalid_policy", err.Error()
	}
	if err := r.store.CheckHistory(items, info.CompactionBoundary, pol); err != nil {
		return nil, Conflict, "session_diverged", err.Error()
	}

	batch := make(map[string]string)
	brandNew := make(map[string]Result)
	for _, res := range info.Results {
		_, projected := views[res.CallID]
		if res.EligibleShell && known[res.CallID] == res.CallSignature && (res.Latest || projected) {
			batch[res.CallID] = res.Body
			if has, _ := r.store.HasDecision(res.CallID); !has {
				brandNew[res.CallID] = res
			}
		}
	}

	var newViews map[string]string
	if r.router {
		if rs, ok := r.store.(RoutedStore); ok {
			newViews, err = rs.ProjectBatchRoutedWithPolicy(batch, "auto", r.costPolicy)
		} else {
			newViews, err = r.store.ProjectBatch(batch)
		}
	} else {
		newViews, err = r.store.ProjectBatch(batch)
	}
	if err != nil {
		return nil, Conflict, "projection_failed", err.Error()
	}

	wrapped := make(map[string]string, len(existing)+len(newViews))
	for k, v := range existing {
		wrapped[k] = v
	}
	for _, res := range info.Results {
		if view, ok := newViews[res.CallID]; ok {
			wrapped[res.CallID] = res.Prefix + view
		}
	}

	outbound, err := r.codec.Prepare(body, wrapped)
	if err != nil {
		return nil, Conflict, "prepare_failed", err.Error()
	}
	outItems, err := r.codec.Prefix(outbound)
	if err != nil {
		return nil, BadRequest, "invalid_output_history", err.Error()
	}
	if err := r.store.AdvanceHistory(outItems, info.CompactionBoundary, pol); err != nil {
		return nil, Conflict, "session_diverged", err.Error()
	}

	if len(brandNew) > 0 {
		var elig, proj, before, after int64
		for cid, res := range brandNew {
			elig++
			before += int64(len(res.Body))
			view := newViews[cid]
			after += int64(len(view))
			if view != res.Body {
				proj++
			}
		}
		_ = r.store.UpdateStats(func(v *session.Stats) {
			v.EligibleOutputs += elig
			v.ProjectedOutputs += proj
			v.BeforeBytes += before
			v.AfterBytes += after
		})
	}
	r.checkOutboundCacheGuards(outbound, info)
	if r.router {
		turns := make([]trajectory.Turn, 0, len(info.Results))
		for _, res := range info.Results {
			text := res.Body
			if view, ok := wrapped[res.CallID]; ok {
				text = view
			}
			turns = append(turns, trajectory.Turn{
				ID:         res.CallID,
				Role:       "tool",
				ToolOutput: text,
				Tokens:     compact.EstimateTokens(text).Tokens,
			})
		}
		r.lastPressurePlan = trajectory.PlanPressureAndCheckpoint(turns, trajectory.PressurePolicy{
			MaskBudget: trajectory.MaskBudget{
				Limit:      128000,
				Reserve:    16000,
				KeepRecent: 4,
			},
			UserIntent: "proxy-session",
		})
	}
	return outbound, 0, "", ""
}

type outboundConfigProbe struct {
	Reasoning struct {
		Effort string `json:"effort"`
	} `json:"reasoning"`
	Text struct {
		Format struct {
			Type string `json:"type"`
		} `json:"format"`
	} `json:"text"`
}

func extractConfigFingerprint(body []byte) string {
	var probe outboundConfigProbe
	if err := json.Unmarshal(body, &probe); err != nil {
		return ""
	}
	if probe.Reasoning.Effort == "" && probe.Text.Format.Type == "" {
		return ""
	}
	return probe.Reasoning.Effort + "|" + probe.Text.Format.Type
}

// extractToolsFingerprint hashes `tools` with sorted keys, because bodies that
// skip Prepare keep the client's key order. ok is false only for unparsable bodies.
func extractToolsFingerprint(body []byte) (string, bool) {
	var probe struct {
		Tools any `json:"tools"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return "", false
	}
	canonical, err := json.Marshal(probe.Tools)
	if err != nil {
		return "", false
	}
	return fmt.Sprintf("%x", sha256.Sum256(canonical)), true
}

func (r *Coordinator) checkOutboundCacheGuards(body []byte, info RequestInfo) {
	toolBurst := len(info.Results) > 20 && info.CompactionBoundary == ""
	// The compaction item stays in every later request, so only a new one re-pins.
	newBoundary := info.CompactionBoundary != "" && info.CompactionBoundary != r.guardBoundary
	if newBoundary {
		r.guardBoundary = info.CompactionBoundary
	}
	configFlip := false
	if fp := extractConfigFingerprint(body); fp != "" {
		if newBoundary {
			r.pinnedConfig = fp
		} else if r.pinnedConfig == "" {
			r.pinnedConfig = fp
		} else if fp != r.pinnedConfig {
			configFlip = true
			r.pinnedConfig = fp
		}
	}
	toolsChange := false
	if fp, ok := extractToolsFingerprint(body); ok {
		if newBoundary || !r.toolsPinned {
			r.pinnedTools, r.toolsPinned = fp, true
		} else if fp != r.pinnedTools {
			toolsChange = true
			r.pinnedTools = fp
		}
	}
	if toolBurst || configFlip || toolsChange {
		_ = r.store.UpdateStats(func(v *session.Stats) {
			if toolBurst {
				v.ToolBurstLookbackWarnings++
			}
			if configFlip {
				v.ConfigFlipWarnings++
			}
			if toolsChange {
				v.ToolsChangeWarnings++
			}
		})
	}
}

func (r *Coordinator) RecordResponse(compactEndpoint bool, parsed ParsedResponse) {
	r.sessionMu.Lock()
	defer r.sessionMu.Unlock()

	if parsed.UsagePresent {
		bustDetected := false
		belowFloor := false
		if parsed.Usage.InputTokens != nil && *parsed.Usage.InputTokens > 0 && parsed.Usage.CachedInputTokens != nil {
			turnRatio := float64(*parsed.Usage.CachedInputTokens) / float64(*parsed.Usage.InputTokens)
			if r.hasCacheBaseline && !r.skipNextBustCheck && r.lastCacheRatio >= 0.50 && *parsed.Usage.InputTokens >= 1024 && turnRatio < 0.15 {
				bustDetected = true
			}
			if *parsed.Usage.CachedInputTokens == 0 && *parsed.Usage.InputTokens < 1024 {
				belowFloor = true
			}
			r.lastCacheRatio = turnRatio
			r.hasCacheBaseline = true
			r.skipNextBustCheck = false
		}
		_ = r.store.UpdateStats(func(v *session.Stats) {
			if parsed.Usage.TotalTokens != nil {
				if v.Unmeasured > 0 {
					v.Unmeasured--
				}
				v.MeasuredTokens += *parsed.Usage.TotalTokens
			}
			if parsed.Usage.InputTokens != nil {
				v.InputTokens += *parsed.Usage.InputTokens
			}
			if v.CacheReportedInputTokens == 0 && v.CachedInputTokens > 0 {
				// State written before cache_reported_input_tokens existed: all its input counted toward the ratio.
				v.CacheReportedInputTokens = v.InputTokens - inputDelta(parsed.Usage.InputTokens)
			}
			if parsed.Usage.CachedInputTokens != nil {
				v.CachedInputTokens += *parsed.Usage.CachedInputTokens
				if parsed.Usage.InputTokens != nil {
					v.CacheReportedInputTokens += *parsed.Usage.InputTokens
				}
			}
			// The ratio only counts input from responses that reported a cached figure, so unreported turns do not pull it down.
			if v.CacheReportedInputTokens > 0 {
				v.CacheHitRatio = float64(v.CachedInputTokens) / float64(v.CacheReportedInputTokens)
			}
			if bustDetected {
				v.CacheBustAlerts++
			}
			if belowFloor {
				v.PrefixBelowFloorWarnings++
			}
			if parsed.Usage.CacheWriteTokens != nil {
				v.CacheWriteTokens += *parsed.Usage.CacheWriteTokens
				v.CacheWriteMeasurements++
			}
			if parsed.Usage.CacheWrite30mTokens != nil && parsed.Usage.CacheWrite12hTokens != nil {
				v.CacheWrite30mTokens += *parsed.Usage.CacheWrite30mTokens
				v.CacheWrite12hTokens += *parsed.Usage.CacheWrite12hTokens
				v.CacheWriteTTLMeasurements++
			}
			if parsed.Usage.OutputTokens != nil {
				v.OutputTokens += *parsed.Usage.OutputTokens
			}
			if parsed.Usage.ReasoningTokens != nil {
				v.ReasoningTokens += *parsed.Usage.ReasoningTokens
			}
		})
	}

	if r.mode != "compact" {
		return
	}
	if compactEndpoint {
		if len(parsed.CompactedWindow) > 0 {
			_ = r.store.RememberCompactedWindow(parsed.CompactedWindow)
			_ = r.store.UpdateStats(func(v *session.Stats) { v.PostCompact++ })
			r.skipNextBustCheck = true
			r.hasCacheBaseline = false
		}
		return
	}
	if parsed.Status == "completed" {
		if len(parsed.Calls) > 0 {
			_ = r.store.RecordCalls(parsed.Calls)
		}
		if parsed.CompactionBoundary != "" {
			_ = r.store.RememberBoundary(parsed.CompactionBoundary, nil)
			_ = r.store.UpdateStats(func(v *session.Stats) { v.PostCompact++ })
			r.skipNextBustCheck = true
			r.hasCacheBaseline = false
		}
	}
}

func inputDelta(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
