package fs

import domain "hypercompact/internal/domain/session"

type Stats = domain.Stats

func (s *Store) Stats() Stats { s.mu.Lock(); defer s.mu.Unlock(); return s.data.Stats }
func (s *Store) UpdateStats(update func(*Stats)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWritable(); err != nil {
		return err
	}
	d := s.data
	update(&d.Stats)
	if err := s.saveMetadata(d); err != nil {
		return err
	}
	s.data = d
	return nil
}
