package session

// Stats contains session totals for observations with available measurements.
// A missing attempt or usage breakdown is counted separately from measured zero.
type Stats struct {
	HookEligible   int64   `json:"eligible_bash_events"`
	HookChanged    int64   `json:"changed_bash_events"`
	BeforeBytes    int64   `json:"eligible_stdout_bytes"`
	AfterBytes     int64   `json:"presented_stdout_bytes"`
	PreCompact     int64   `json:"native_precompact_events"`
	PostCompact    int64   `json:"native_postcompact_events"`
	Attempts       int64   `json:"api_attempts"`
	Failed         int64   `json:"failed_or_interrupted_attempts"`
	Unmeasured     int64   `json:"attempts_without_complete_token_totals"`
	MeasuredTokens int64   `json:"tokens_from_complete_attempts"`
	Unpriced       int64   `json:"attempts_without_standard_token_cost"`
	EstimatedUSD   float64 `json:"standard_token_usd_from_priced_attempts"`
}

func (s *Store) Stats() Stats { s.mu.Lock(); defer s.mu.Unlock(); return s.data.Stats }
func (s *Store) UpdateStats(update func(*Stats)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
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
