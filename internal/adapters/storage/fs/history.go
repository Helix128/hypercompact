package fs

import domain "hypercompact/internal/domain/session"

func (s *Store) HasHistory() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.History.Digest != ""
}

func (s *Store) CheckHistory(items []string, boundary, policy string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkHistory(items, boundary, policy)
}
func (s *Store) checkHistory(items []string, boundary, policy string) error {
	if err := s.check(); err != nil {
		return err
	}
	return s.data.History.Check(items, boundary, policy)
}

func (s *Store) AdvanceHistory(items []string, boundary, policy string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWritable(); err != nil {
		return err
	}
	if err := s.checkHistory(items, boundary, policy); err != nil {
		return err
	}
	d := s.data
	fingerprint := domain.Digest(items)
	if d.History.Sent[fingerprint] {
		return nil
	}
	h := domain.History{Digest: fingerprint, Items: items, Policy: policy, Sent: map[string]bool{}}
	for k := range d.History.Sent {
		h.Sent[k] = true
	}
	h.Sent[fingerprint] = true
	d.History = h
	if err := s.save(d); err != nil {
		return err
	}
	s.data = d
	return nil
}

// SummaryTail validates an explicit request to summarize just an older prefix.
func (s *Store) SummaryTail(items []string, policy string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return nil, err
	}
	return s.data.History.SummaryTail(items, policy)
}

func (s *Store) RememberBoundary(boundary string, tail []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWritable(); err != nil {
		return err
	}
	if boundary == "" {
		return nil
	}
	d := s.data
	d.History.NextBoundary = boundary
	d.History.Tail = tail
	if err := s.save(d); err != nil {
		return err
	}
	s.data = d
	return nil
}
func (s *Store) RememberCompactedWindow(window []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWritable(); err != nil {
		return err
	}
	if len(window) == 0 {
		return nil
	}
	d := s.data
	d.History.CompactedPrefix = append([]string{}, window...)
	if err := s.save(d); err != nil {
		return err
	}
	s.data = d
	return nil
}
