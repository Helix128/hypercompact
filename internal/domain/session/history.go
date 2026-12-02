package session

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// Keep digests, not conversation text. A delivered request may be retried after
// later requests; recognizing a retry must not move the active frontier back.
type History struct {
	Items           []string        `json:"items"`
	Tail            []string        `json:"tail,omitempty"`
	CompactedPrefix []string        `json:"compacted_prefix,omitempty"`
	Digest          string          `json:"digest"`
	Policy          string          `json:"policy"`
	Sent            map[string]bool `json:"sent,omitempty"`
	NextBoundary    string          `json:"next_boundary,omitempty"`
}

func Digest(items []string) string {
	h := sha256.Sum256([]byte(strings.Join(items, "\n")))
	return hex.EncodeToString(h[:])
}

func (h History) Check(items []string, boundary, policy string) error {
	if h.Digest == "" {
		return nil
	}
	if h.Policy != policy {
		return errors.New("system or tool configuration differs; start a fresh API session")
	}
	if h.Sent[Digest(items)] || (len(items) >= len(h.Items) && Digest(items[:len(h.Items)]) == h.Digest) {
		return nil
	}
	if len(h.CompactedPrefix) > 0 && len(items) >= len(h.CompactedPrefix) && Digest(items[:len(h.CompactedPrefix)]) == Digest(h.CompactedPrefix) {
		return nil
	}
	if boundary != "" && h.NextBoundary == boundary {
		if len(items) >= 1+len(h.Tail) && Digest(items[1:1+len(h.Tail)]) == Digest(h.Tail) {
			return nil
		}
		for i, item := range items {
			if item == boundary && len(items) >= i+1+len(h.Tail) && Digest(items[i+1:i+1+len(h.Tail)]) == Digest(h.Tail) {
				return nil
			}
		}
	}
	return ErrDiverged
}
func (h History) SummaryTail(items []string, policy string) ([]string, error) {
	if len(items) == 0 {
		return nil, errors.New("cannot summarize empty history")
	}
	if h.Digest != "" && len(items) < len(h.Items) && policy == h.Policy && Digest(h.Items[:len(items)]) == Digest(items) {
		return append([]string{}, h.Items[len(items):]...), nil
	}
	return nil, h.Check(items, "", policy)
}

// SessionIDForKey derives a deterministic 32-hex session ID from arbitrary key parts.
func SessionIDForKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}
