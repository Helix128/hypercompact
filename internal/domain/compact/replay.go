package compact

import (
	"fmt"
	"strings"
)

const (
	PassingGroupsV1 = "codec/v1/passing-groups"
	JSONColumnsV1   = "codec/v1/json-columns"
)

var pinnedCandidateKinds = map[string]string{
	TableSchemaV1:         TableSchemaV1,
	SearchGroupedV1:       SearchGroupedV1,
	MixedTestsV1:          MixedTestsV1,
	PathPrefixV1:          PathPrefixV1,
	DiagnosticsColumnarV1: DiagnosticsColumnarV1,
	PassingGroupsV1:       PassingGroupsV1,
	JSONColumnsV1:         JSONColumnsV1,
}

// AllCodecKindsV1 returns a fresh map of all versioned codec/v1/* kinds plus
// the legacy existing-fold, which replays through Compact for the stored kind.
func AllCodecKindsV1() map[string]bool {
	return map[string]bool{
		TableSchemaV1:         true,
		SearchGroupedV1:       true,
		MixedTestsV1:          true,
		PathPrefixV1:          true,
		DiagnosticsColumnarV1: true,
		PassingGroupsV1:       true,
		JSONColumnsV1:         true,
		ExistingFold:          true,
	}
}

// SelectStructuralReplay offers the native hook codecs before the legacy fold.
// Persisting the selected kind keeps replays independent of future selection.
func SelectStructuralReplay(kind, original, id, recoverCmd string) (string, string) {
	if candidate, ok := structuralCandidate(kind, original, id, recoverCmd); ok {
		return candidate.Kind, candidate.Text
	}
	if view, ok := Replay(kind, original, id, recoverCmd); ok {
		return kind, view
	}
	return kind, original
}

// SelectReplay limits routing to codecs with a pinned on-disk implementation.
func SelectReplay(kind, original, id, recoverCmd string, minimumSavings float64, cost func(Candidate) (Costs, bool)) (string, string) {
	return SelectReplayWithApproved(kind, original, id, recoverCmd, minimumSavings, AllCodecKindsV1(), cost)
}

// SelectReplayWithApproved routes among caller-approved pinned codecs.
func SelectReplayWithApproved(kind, original, id, recoverCmd string, minimumSavings float64, approved map[string]bool, cost func(Candidate) (Costs, bool)) (string, string) {
	if cost == nil || len(approved) == 0 {
		return kind, original
	}
	selected := Select(Candidates(kind, original, id, recoverCmd), minimumSavings, approved, cost)
	if selected.Kind == ExistingFold {
		// Replay of the caller's kind must reproduce the selected view exactly;
		// unknown codec/ versions report unsupported and fall through to literal.
		if view, supported := Replay(kind, original, id, recoverCmd); supported && view == selected.Text {
			return kind, view
		}
		return kind, original
	}
	pinned := pinnedCandidateKinds[selected.Kind]
	if pinned != "" {
		view, supported := Replay(pinned, original, id, recoverCmd)
		if supported && view == selected.Text {
			return pinned, view
		}
	}
	return kind, original
}

// Replay dispatches a pinned representation independently of candidate
// generation and selection. Older sessions use their existing family.
func Replay(kind, original, id, recoverCmd string) (string, bool) {
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	pointer := fmt.Sprintf("\n[recover: %s %s]", recoverCmd, id)
	switch kind {
	case PassingGroupsV1:
		if view, ok := PassingGroups(original, id, recoverCmd); ok {
			return view, true
		}
		return original, true
	case JSONColumnsV1:
		if view, ok := JSONColumns(original, id, recoverCmd); ok {
			return view, true
		}
		return original, true
	case TableSchemaV1:
		if view, ok := tableSchemaView(original, pointer); ok {
			return view, true
		}
		return original, true
	case SearchGroupedV1:
		if view, ok := searchGroupedView(original, pointer); ok {
			return view, true
		}
		return original, true
	case MixedTestsV1:
		if view, ok := mixedTestsView(original, id, recoverCmd, pointer); ok {
			return view, true
		}
		return original, true
	case PathPrefixV1:
		if view, ok := pathPrefixView(original, pointer); ok {
			return view, true
		}
		return original, true
	case DiagnosticsColumnarV1:
		if col, ok := diagnosticsColumnarView(original, pointer, true); ok {
			return col, true
		}
		return original, true
	default:
		if strings.HasPrefix(kind, "codec/") {
			return "", false
		}
		return Compact(kind, original, id, recoverCmd), true
	}
}
