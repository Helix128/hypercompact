package hooks

import (
	"errors"

	"hypercompact/internal/domain/policy"
	"hypercompact/internal/domain/session"
)

type Handle interface {
	ProjectAuto(string, string) (string, error)
	ProjectKind(string, string, string) (string, error)
	UpdateStats(func(*session.Stats)) error
	Stats() session.Stats
	RecentRefs(int) ([]string, error)
	Close() error
}

type Open func() (Handle, error)

// Project preserves the original output when state cannot be persisted.
func Project(open Open, mode, id, kind, original string, failOpen bool) (string, error) {
	s, err := open()
	if err != nil {
		return original, err
	}
	defer s.Close()
	result := original
	if mode == "compact" {
		if kind == "" {
			result, err = s.ProjectAuto(id, original)
		} else {
			result, err = s.ProjectKind(id, kind, original)
		}
		if err != nil {
			if !failOpen {
				return original, err
			}
			result = original
		}
	}
	_ = s.UpdateStats(func(v *session.Stats) {
		v.HookEligible++
		v.BeforeBytes += int64(len(original))
		v.AfterBytes += int64(len(result))
		if result != original {
			v.HookChanged++
		}
	})
	return result, nil
}

func Event(open Open, event string) []string {
	s, err := open()
	if err != nil {
		return nil
	}
	defer s.Close()
	_ = s.UpdateStats(func(v *session.Stats) {
		switch event {
		case "PreCompact":
			v.PreCompact++
		case "PostCompact":
			v.PostCompact++
		case "PostToolUseFailure":
			v.ToolFailures++
		}
	})
	if event == "PostCompact" {
		refs, _ := s.RecentRefs(8)
		return refs
	}
	return nil
}

func Report(open Open) (session.Stats, bool) {
	s, err := open()
	if err != nil {
		return session.Stats{}, false
	}
	defer s.Close()
	st := s.Stats()
	if st.HookChanged <= st.ReportedChanged || st.BeforeBytes <= 0 {
		return st, false
	}
	_ = s.UpdateStats(func(v *session.Stats) { v.ReportedChanged = st.HookChanged })
	return st, true
}

// Show searches agents in order, preserving the first recoverable reference.
func Show(agents []string, ref, sessionID string, find func(string, string, string) (string, error)) (string, error) {
	for _, agent := range agents {
		if text, err := find(agent, ref, sessionID); err == nil {
			return text, nil
		}
	}
	return "", errors.New("reference unavailable")
}

// Statistics selects one session or aggregates the hook counters across sessions.
func Statistics(agents []string, sessionID string, one func(string, string) (session.Stats, error), list func(string) ([]session.Stats, error)) (session.Stats, int, error) {
	if sessionID != "" {
		for _, agent := range agents {
			if st, err := one(agent, sessionID); err == nil {
				return st, 0, nil
			}
		}
		return session.Stats{}, 0, errors.New("session unavailable")
	}
	var total session.Stats
	count := 0
	for _, agent := range agents {
		items, err := list(agent)
		if err != nil {
			continue
		}
		for _, st := range items {
			count++
			total.HookEligible += st.HookEligible
			total.HookChanged += st.HookChanged
			total.BeforeBytes += st.BeforeBytes
			total.AfterBytes += st.AfterBytes
			total.PreCompact += st.PreCompact
			total.PostCompact += st.PostCompact
		}
	}
	return total, count, nil
}

// PlanCommand wraps eligible commands for the shared hook runner.
func PlanCommand(command, selfBin, agent, sessionID, callID, mode string) (string, bool) {
	argv, mergeStderr, useShell, ok := policy.ShouldWrapCommand(command)
	if !ok {
		return "", false
	}
	return policy.BuildWrappedCommand(selfBin, agent, sessionID, callID, mode, mergeStderr, useShell, argv), true
}
