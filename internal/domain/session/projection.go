package session

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"unicode/utf8"

	"hypercompact/internal/domain/compact"
)

func Hash(text string) string { h := sha256.Sum256([]byte(text)); return hex.EncodeToString(h[:]) }
func VerifyDecision(d Decision, recoverCmd string) bool {
	return Hash(d.Original) == d.Hash && compact.Compact(d.Kind, d.Original, d.ID, recoverCmd) == d.View
}
func Project(state *State, inputs map[string]string, kind, recCmd string, newID func() (string, error)) (map[string]string, bool, error) {
	d := *state
	d.Decisions = map[string]Decision{}
	for k, v := range state.Decisions {
		d.Decisions[k] = v
	}

	out := map[string]string{}
	changed := false
	for id, original := range inputs {
		if len(id) == 0 || len(id) > 1024 {
			return nil, false, errors.New("invalid call id")
		}
		if old, ok := d.Decisions[id]; ok {
			if old.ID != "" {
				if !VerifyDecision(old, recCmd) {
					return nil, false, errors.New("session integrity failure")
				}
				if old.Hash != Hash(original) && original != old.View {
					return nil, false, ErrDiverged
				}
				out[id] = old.View
			} else {
				if old.Hash != Hash(original) {
					return nil, false, ErrDiverged
				}
				out[id] = original
			}
			continue
		}
		rec := Decision{Hash: Hash(original), Kind: kind}
		if len(original) >= 4096 && len(original) <= (1<<20) && utf8.ValidString(original) {
			rid, err := newID()
			if err != nil {
				return nil, false, err
			}
			view := compact.Compact(kind, original, rid, recCmd)
			if len(view)+512 <= len(original) && len(view)*5 <= len(original)*4 {
				rec.ID = rid
				rec.View = view
				rec.Original = original
			}
		}
		d.Decisions[id] = rec
		if rec.ID != "" {
			out[id] = rec.View
		} else {
			out[id] = original
		}
		changed = true
	}
	*state = d
	return out, changed, nil
}

// VerifyDecisions checks that transformed decisions remain intact on disk.
func VerifyDecisions(memory, disk map[string]Decision, recoverCmd string) error {
	for id, mem := range memory {
		if mem.ID == "" {
			continue
		}
		onDisk, ok := disk[id]
		if !ok || onDisk.ID != mem.ID || onDisk.Hash != mem.Hash || onDisk.Original != mem.Original || onDisk.View != mem.View {
			return errors.New("transformed session state missing on disk")
		}
		if !VerifyDecision(onDisk, recoverCmd) {
			return errors.New("session integrity failure")
		}
	}
	return nil
}
