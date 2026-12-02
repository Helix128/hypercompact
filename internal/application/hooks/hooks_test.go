package hooks

import (
	"errors"
	"testing"

	"hypercompact/internal/domain/session"
)

type handle struct {
	stats session.Stats
	fail  bool
}

func (h *handle) ProjectAuto(_, original string) (string, error) {
	if h.fail {
		return "", errors.New("failed")
	}
	return "short", nil
}
func (h *handle) ProjectKind(id, _, original string) (string, error) {
	return h.ProjectAuto(id, original)
}
func (h *handle) UpdateStats(f func(*session.Stats)) error { f(&h.stats); return nil }
func (h *handle) Stats() session.Stats                     { return h.stats }
func (h *handle) RecentRefs(int) ([]string, error)         { return []string{"ref"}, nil }
func (h *handle) Close() error                             { return nil }
func TestProjectAndRecoverySelection(t *testing.T) {
	h := &handle{}
	open := func() (Handle, error) { return h, nil }
	got, err := Project(open, "compact", "id", "", "original", false)
	if err != nil || got != "short" || h.stats.HookChanged != 1 {
		t.Fatalf("project: %q %+v %v", got, h.stats, err)
	}
	h.fail = true
	got, err = Project(open, "compact", "id", "", "original", false)
	if err == nil || got != "original" || h.stats.HookEligible != 1 {
		t.Fatal("projection must preserve original on failure")
	}
	got, err = Project(open, "compact", "id", "", "original", true)
	if err != nil || got != "original" || h.stats.HookEligible != 2 {
		t.Fatal("fail-open projection must record the original output")
	}
	got, err = Show([]string{"first", "second"}, "ref", "", func(agent, _, _ string) (string, error) {
		if agent == "first" {
			return "", errors.New("missing")
		}
		return "recovered", nil
	})
	if err != nil || got != "recovered" {
		t.Fatalf("show: %q %v", got, err)
	}
}
func TestStatisticsAggregate(t *testing.T) {
	st, n, err := Statistics([]string{"one", "two"}, "", nil, func(a string) ([]session.Stats, error) {
		if a == "one" {
			return nil, errors.New("missing")
		}
		return []session.Stats{{HookEligible: 2, BeforeBytes: 12}, {HookChanged: 1, AfterBytes: 4}}, nil
	})
	if err != nil || n != 2 || st.HookEligible != 2 || st.HookChanged != 1 || st.BeforeBytes != 12 || st.AfterBytes != 4 {
		t.Fatalf("statistics: %+v %d %v", st, n, err)
	}
}
