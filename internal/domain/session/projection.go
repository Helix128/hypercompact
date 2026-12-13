package session

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"

	"hypercompact/internal/domain/compact"
)

func Hash(text string) string { h := sha256.Sum256([]byte(text)); return hex.EncodeToString(h[:]) }

// Keep the view digest in Kind so older readers retain it when rewriting state.
const semanticKind = "codec/v1/semantic/"

func semanticKindFor(d Decision) string {
	return semanticKind + decisionDigest(d)
}

func decisionDigest(d Decision) string {
	return Hash(d.ID + ":" + d.Hash + ":" + d.View)
}

func semanticFooter(recoverCmd, ref string) string {
	if recoverCmd == "" {
		recoverCmd = "hypercomp show"
	}
	return "\n[recover: " + recoverCmd + " " + ref + "]"
}

// SemanticDecision binds a verified summary to the original and its local ref.
func SemanticDecision(original, summary, ref, recoverCmd string) (Decision, bool) {
	view := summary + semanticFooter(recoverCmd, ref)
	if !projectionSaves(original, view) {
		return Decision{}, false
	}
	d := Decision{Hash: Hash(original), ID: ref, Original: original, View: view}
	d.Kind = semanticKindFor(d)
	return d, true
}

func projectionSaves(original, view string) bool {
	return len(view)+512 <= len(original) && len(view)*5 <= len(original)*4
}

func VerifyDecision(d Decision, recoverCmd string) bool {
	if Hash(d.Original) != d.Hash {
		return false
	}
	if strings.HasPrefix(d.Kind, semanticKind) {
		return d.ID != "" && strings.HasSuffix(d.View, semanticFooter(recoverCmd, d.ID)) &&
			d.Kind == semanticKindFor(d)
	}
	if kind, repeated := strings.CutPrefix(d.Kind, repeatKind); repeated {
		ref, digest, ok := strings.Cut(kind, "/")
		return ok && ref != "" && d.ID != "" && strings.HasSuffix(d.View, semanticFooter(recoverCmd, ref)) &&
			digest == decisionDigest(d)
	}
	view, ok := replay(d.Kind, d.Original, d.ID, recoverCmd)
	return ok && view == d.View
}

// FutureKind reports a decision written by a newer build: its kind cannot be
// replayed here but its original still matches the hash. Its stored view is
// unverifiable, so callers present or recover the original instead.
func FutureKind(d Decision, recoverCmd string) bool {
	if strings.HasPrefix(d.Kind, semanticKind) || strings.HasPrefix(d.Kind, repeatKind) || Hash(d.Original) != d.Hash {
		return false
	}
	_, ok := replay(d.Kind, d.Original, d.ID, recoverCmd)
	return !ok
}

// replay adds the session-level persistent-effect family in front of the
// shared compact dispatcher, so Project and VerifyDecision stay byte-identical.
func replay(kind, original, id, recoverCmd string) (string, bool) {
	if kind == compact.PersistentKind {
		return compact.FoldPersistent(original, id, recoverCmd), true
	}
	return compact.Replay(kind, original, id, recoverCmd)
}

// prefixTaken reports whether a new recovery ID would share a lookup prefix
// with a stored one; short IDs are only useful while they stay unique.
func prefixTaken(decisions map[string]Decision, rid string) bool {
	for _, d := range decisions {
		if d.ID == "" {
			continue
		}
		n := min(len(d.ID), len(rid))
		if d.ID[:n] == rid[:n] {
			return true
		}
	}
	return false
}

// NewProjectionRef reserves a ref against the current decisions under the writer lock.
func NewProjectionRef(decisions map[string]Decision, newID func() (string, error)) (string, error) {
	rid, err := newID()
	for tries := 0; err == nil && prefixTaken(decisions, rid); tries++ {
		if tries == 8 {
			return "", errors.New("could not mint a unique reference")
		}
		rid, err = newID()
	}
	return rid, err
}

func Project(state *State, inputs map[string]string, kind, recCmd string, newID func() (string, error), route func(string, string) (string, string), repeatPolicy *compact.CostPolicy) (map[string]string, bool, error) {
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
				if FutureKind(old, recCmd) {
					if old.Hash != Hash(original) && original != old.View {
						return nil, false, ErrDiverged
					}
					out[id] = old.Original
					continue
				}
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
			rid, err := NewProjectionRef(d.Decisions, newID)
			if err != nil {
				return nil, false, err
			}
			var view string
			supported := true
			if route != nil {
				rec.Kind, view = route(original, rid)
			} else {
				view, supported = replay(kind, original, rid, recCmd)
			}
			if supported && projectionSaves(original, view) {
				rec.ID = rid
				rec.View = view
				rec.Original = original
				if kind == "auto" && repeatPolicy != nil {
					rec = repeatDecision(state.Decisions, rec, recCmd, *repeatPolicy)
				}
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
		if !ok || onDisk.ID != mem.ID || onDisk.Kind != mem.Kind || onDisk.Hash != mem.Hash || onDisk.Original != mem.Original || onDisk.View != mem.View {
			return errors.New("transformed session state missing on disk")
		}
		if !VerifyDecision(onDisk, recoverCmd) && !FutureKind(onDisk, recoverCmd) {
			return errors.New("session integrity failure")
		}
	}
	return nil
}
