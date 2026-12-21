package session

// Stats contains session totals for observations with available measurements.
// A missing attempt or usage breakdown is counted separately from measured zero.
type Stats struct {
	AIAttempted               int64   `json:"ai_attempted,omitempty"`
	AIAccepted                int64   `json:"ai_accepted,omitempty"`
	AIRejectedInvariants      int64   `json:"ai_rejected_invariants,omitempty"`
	AIRejectedSavings         int64   `json:"ai_rejected_savings,omitempty"`
	AIFailedOrTimeout         int64   `json:"ai_failed_or_timeout,omitempty"`
	HookEligible              int64   `json:"eligible_bash_events"`
	HookChanged               int64   `json:"changed_bash_events"`
	BeforeBytes               int64   `json:"eligible_stdout_bytes"`
	AfterBytes                int64   `json:"presented_stdout_bytes"`
	PreCompact                int64   `json:"native_precompact_events"`
	PostCompact               int64   `json:"native_postcompact_events"`
	ToolFailures              int64   `json:"tool_failures,omitempty"`
	ReportedChanged           int64   `json:"reported_changed_events,omitempty"`
	Attempts                  int64   `json:"api_attempts"`
	Failed                    int64   `json:"failed_or_interrupted_attempts"`
	Unmeasured                int64   `json:"attempts_without_complete_token_totals"`
	MeasuredTokens            int64   `json:"tokens_from_complete_attempts"`
	Unpriced                  int64   `json:"attempts_without_standard_token_cost"`
	EstimatedUSD              float64 `json:"standard_token_usd_from_priced_attempts"`
	EligibleOutputs           int64   `json:"eligible_tool_outputs,omitempty"`
	ProjectedOutputs          int64   `json:"projected_tool_outputs,omitempty"`
	InputTokens               int64   `json:"input_tokens,omitempty"`
	CachedInputTokens         int64   `json:"cached_input_tokens,omitempty"`
	CacheReportedInputTokens  int64   `json:"cache_reported_input_tokens,omitempty"`
	CacheHitRatio             float64 `json:"cache_hit_ratio,omitempty"`
	CacheBustAlerts           int64   `json:"cache_bust_alerts,omitempty"`
	PrefixBelowFloorWarnings  int64   `json:"prefix_below_floor_warnings,omitempty"`
	ToolBurstLookbackWarnings int64   `json:"tool_burst_lookback_warnings,omitempty"`
	ConfigFlipWarnings        int64   `json:"config_flip_warnings,omitempty"`
	ToolsChangeWarnings       int64   `json:"tools_change_warnings,omitempty"`
	CacheWriteTokens          int64   `json:"cache_write_tokens,omitempty"`
	CacheWrite30mTokens       int64   `json:"cache_write_30m_tokens,omitempty"`
	CacheWrite12hTokens       int64   `json:"cache_write_12h_tokens,omitempty"`
	CacheWriteMeasurements    int64   `json:"attempts_with_cache_write_tokens,omitempty"`
	CacheWriteTTLMeasurements int64   `json:"attempts_with_cache_write_ttls,omitempty"`
	OutputTokens              int64   `json:"output_tokens,omitempty"`
	ReasoningTokens           int64   `json:"reasoning_tokens,omitempty"`
	TotalLatencyMs            int64   `json:"total_latency_ms,omitempty"`
	LocalStoreReads           int64   `json:"local_store_reads,omitempty"`
	LocalStoreHits            int64   `json:"local_store_hits,omitempty"`
	LocalStoreBytesScanned    int64   `json:"local_store_bytes_scanned,omitempty"`
}
