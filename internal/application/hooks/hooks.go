package hooks

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"hypercompact/internal/domain/compact"
	"hypercompact/internal/domain/policy"
	"hypercompact/internal/domain/session"
)

// RoutedHandle is an optional Handle capability for cost-policy-driven projection.
type RoutedHandle interface {
	ProjectRoutedWithPolicy(id, kind, original string, costPolicy compact.CostPolicy) (string, error)
}

type Handle interface {
	ProjectAuto(string, string) (string, error)
	ProjectKind(string, string, string) (string, error)
	UpdateStats(func(*session.Stats)) error
	Stats() session.Stats
	RecentRefs(int) ([]string, error)
	Close() error
}

type Open func() (Handle, error)

// SemanticProjection owns the writer lifetimes across candidate preparation.
type SemanticProjection func(open Open, id, kind, original string, policy compact.CostPolicy) (string, error)

func ProjectWithSemantic(open Open, mode, id, kind, original string, failOpen, router bool, semantic SemanticProjection) (string, error) {
	if semantic == nil || mode != "compact" || !router {
		return ProjectWithOptions(open, mode, id, kind, original, failOpen, router)
	}
	if kind == "" {
		kind = "auto"
	}
	result, err := semantic(open, id, kind, original, compact.DefaultCostPolicy())
	if err != nil {
		if !failOpen {
			return original, err
		}
		result = original
	}
	if s, err := open(); err == nil {
		defer s.Close()
		recordProjection(s, original, result)
	}
	return result, nil
}

// Project preserves the original output when state cannot be persisted.
func Project(open Open, mode, id, kind, original string, failOpen bool) (string, error) {
	return ProjectWithOptions(open, mode, id, kind, original, failOpen, false)
}

// ProjectWithOptions preserves the original output when state cannot be persisted,
// optionally opting into cost-policy-driven codec routing when router is true.
func ProjectWithOptions(open Open, mode, id, kind, original string, failOpen, router bool) (string, error) {
	s, err := open()
	if err != nil {
		return original, err
	}
	defer s.Close()
	result := original
	if mode == "compact" {
		if router {
			if rh, ok := s.(RoutedHandle); ok {
				routedKind := kind
				if routedKind == "" {
					routedKind = "auto"
				}
				result, err = rh.ProjectRoutedWithPolicy(id, routedKind, original, compact.DefaultCostPolicy())
			} else if kind == "" {
				result, err = s.ProjectAuto(id, original)
			} else {
				result, err = s.ProjectKind(id, kind, original)
			}
		} else if kind == "" {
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
	recordProjection(s, original, result)
	return result, nil
}

func recordProjection(s Handle, original, result string) {
	_ = s.UpdateStats(func(v *session.Stats) {
		v.HookEligible++
		v.BeforeBytes += int64(len(original))
		v.AfterBytes += int64(len(result))
		if result != original {
			v.HookChanged++
		}
	})
}

// Event records native lifecycle counters without publishing context.
func Event(open Open, event string) {
	s, err := open()
	if err != nil {
		return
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
}

var recoveryRef = regexp.MustCompile(`^[0-9a-f]{8,32}$`)

// CompactionEvidence restores only local evidence identifiers and exit statuses.
func CompactionEvidence(s Handle) string {
	var context []string
	refs, _ := s.RecentRefs(8)
	var safeRefs []string
	for _, ref := range refs {
		if recoveryRef.MatchString(ref) {
			safeRefs = append(safeRefs, ref)
		}
	}
	if len(safeRefs) > 0 {
		context = append(context, "Hypercompact originals still recoverable via `hypercomp show <id>`: "+strings.Join(safeRefs, ", "))
	}
	if log, ok := s.(FailureLog); ok {
		failures, _ := log.Failures()
		var statuses []string
		for _, failure := range failures {
			if failure.Exit != 0 {
				statuses = append(statuses, "exit="+strconv.Itoa(failure.Exit))
			}
		}
		if len(statuses) > 0 {
			context = append(context, "Recent non-zero shell exits: "+strings.Join(statuses, ", ")+". Treat those results as unconfirmed, and remember that output may be partial.")
		}
	}
	return strings.Join(context, "\n")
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

// Show searches agents in order. A full ID returns the first hit; a prefix must
// resolve in exactly one agent, and an ambiguity error is never swallowed.
func Show(agents []string, ref, sessionID string, find func(string, string, string) (string, error)) (string, error) {
	var found string
	hits := 0
	for _, agent := range agents {
		text, err := find(agent, ref, sessionID)
		if errors.Is(err, session.ErrAmbiguousRef) {
			return "", err
		}
		if err != nil {
			continue
		}
		if len(ref) == 32 {
			return text, nil
		}
		found, hits = text, hits+1
	}
	switch hits {
	case 0:
		return "", errors.New("reference unavailable")
	case 1:
		return found, nil
	}
	return "", session.ErrAmbiguousRef
}

// FailureLog is an optional Handle capability that remembers non-zero shell exits.
type FailureLog interface {
	RecordFailure(command string, exit int) error
	Failures() ([]session.Failure, error)
}

// ShellLog is an optional Handle capability that remembers which agents have a shell.
type ShellLog interface {
	HasShell(agent string) bool
	RecordShell(agent string) error
}

// RecordFailure stores one non-zero exit; it is best-effort and never blocks a hook.
func RecordFailure(open Open, exit int) {
	if exit == 0 {
		return
	}
	s, err := open()
	if err != nil {
		return
	}
	defer s.Close()
	if log, ok := s.(FailureLog); ok {
		_ = log.RecordFailure("shell", exit)
	}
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
			total.AIAttempted += st.AIAttempted
			total.AIAccepted += st.AIAccepted
			total.AIRejectedInvariants += st.AIRejectedInvariants
			total.AIRejectedSavings += st.AIRejectedSavings
			total.AIFailedOrTimeout += st.AIFailedOrTimeout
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
