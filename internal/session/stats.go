package session

// Stats contains session totals for observations with available measurements.
// A missing attempt or usage breakdown is counted separately from measured zero.
type Stats struct {
	HookEligible      int64   `json:"eligible_bash_events"`
	HookChanged       int64   `json:"changed_bash_events"`
	BeforeBytes       int64   `json:"eligible_stdout_bytes"`
	AfterBytes        int64   `json:"presented_stdout_bytes"`
	PreCompact        int64   `json:"native_precompact_events"`
	PostCompact       int64   `json:"native_postcompact_events"`
	ToolFailures      int64   `json:"tool_failures,omitempty"`
	ReportedChanged   int64   `json:"reported_changed_events,omitempty"`
	Attempts          int64   `json:"api_attempts"`
	Failed            int64   `json:"failed_or_interrupted_attempts"`
	Unmeasured        int64   `json:"attempts_without_complete_token_totals"`
	MeasuredTokens    int64   `json:"tokens_from_complete_attempts"`
	Unpriced          int64   `json:"attempts_without_standard_token_cost"`
	EstimatedUSD      float64 `json:"standard_token_usd_from_priced_attempts"`
	EligibleOutputs   int64   `json:"eligible_tool_outputs,omitempty"`
	ProjectedOutputs  int64   `json:"projected_tool_outputs,omitempty"`
	InputTokens       int64   `json:"input_tokens,omitempty"`
	CachedInputTokens int64   `json:"cached_input_tokens,omitempty"`
	CacheWriteTokens  int64   `json:"cache_write_tokens,omitempty"`
	OutputTokens      int64   `json:"output_tokens,omitempty"`
	ReasoningTokens   int64   `json:"reasoning_tokens,omitempty"`
	TotalLatencyMs    int64   `json:"total_latency_ms,omitempty"`
}

func (s *Store) Stats() Stats { s.mu.Lock(); defer s.mu.Unlock(); return s.data.Stats }
func (s *Store) UpdateStats(update func(*Stats)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWritable(); err != nil {
		return err
	}
	d := s.data
	update(&d.Stats)
	if err := s.save(d); err != nil {
		return err
	}
	s.data = d
	return nil
}
