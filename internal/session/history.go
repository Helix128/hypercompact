package session

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// Keep digests, not conversation text. A delivered request may be retried after
// later requests; recognizing a retry must not move the active frontier back.
type history struct {
	Items           []string        `json:"items"`
	Tail            []string        `json:"tail,omitempty"`
	CompactedPrefix []string        `json:"compacted_prefix,omitempty"`
	Digest          string          `json:"digest"`
	Policy          string          `json:"policy"`
	Sent            map[string]bool `json:"sent,omitempty"`
	NextBoundary    string          `json:"next_boundary,omitempty"`
}

func digest(items []string) string {
	h := sha256.Sum256([]byte(strings.Join(items, "\n")))
	return hex.EncodeToString(h[:])
}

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
	h := s.data.History
	if h.Digest == "" {
		return nil
	}
	if h.Policy != policy {
		return errors.New("system or tool configuration differs; start a fresh API session")
	}
	if h.Sent[digest(items)] || (len(items) >= len(h.Items) && digest(items[:len(h.Items)]) == h.Digest) {
		return nil
	}
	if len(h.CompactedPrefix) > 0 && len(items) >= len(h.CompactedPrefix) && digest(items[:len(h.CompactedPrefix)]) == digest(h.CompactedPrefix) {
		return nil
	}
	if boundary != "" && h.NextBoundary == boundary {
		if len(items) >= 1+len(h.Tail) && digest(items[1:1+len(h.Tail)]) == digest(h.Tail) {
			return nil
		}
		for i, item := range items {
			if item == boundary && len(items) >= i+1+len(h.Tail) && digest(items[i+1:i+1+len(h.Tail)]) == digest(h.Tail) {
				return nil
			}
		}
	}
	return ErrDiverged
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
	fingerprint := digest(items)
	if d.History.Sent[fingerprint] {
		return nil
	}
	h := history{Digest: fingerprint, Items: items, Policy: policy, Sent: map[string]bool{}}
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
	h := s.data.History
	if len(items) == 0 {
		return nil, errors.New("cannot summarize empty history")
	}
	if h.Digest != "" && len(items) < len(h.Items) && policy == h.Policy && digest(h.Items[:len(items)]) == digest(items) {
		return append([]string{}, h.Items[len(items):]...), nil
	}
	return nil, s.checkHistory(items, "", policy)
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
