package compact

import (
	"fmt"
	"strings"
)

// StackFrameRangesV1 and StackOffsetExceptionsV1 are the versioned kinds for Go stack codecs.
const (
	StackFrameRangesV1      = "codec/v1/stack-frame-ranges"
	StackOffsetExceptionsV1 = "codec/v1/stack-offset-exceptions"
)

var pinnedCandidateKinds = map[string]string{
	"stack-frame-ranges":      StackFrameRangesV1,
	"stack-offset-exceptions": StackOffsetExceptionsV1,
	TableSchemaV1:             TableSchemaV1,
	SearchGroupedV1:           SearchGroupedV1,
	MixedTestsV1:              MixedTestsV1,
	PathPrefixV1:              PathPrefixV1,
	DiagnosticsColumnarV1:     DiagnosticsColumnarV1,
}

// AllCodecKindsV1 returns a fresh map of all versioned codec/v1/* kinds.
func AllCodecKindsV1() map[string]bool {
	return map[string]bool{
		StackFrameRangesV1:      true,
		StackOffsetExceptionsV1: true,
		TableSchemaV1:           true,
		SearchGroupedV1:         true,
		MixedTestsV1:            true,
		PathPrefixV1:            true,
		DiagnosticsColumnarV1:   true,
	}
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
	expanded := make(map[string]bool, len(approved)*2)
	for k, v := range approved {
		if !v {
			continue
		}
		expanded[k] = true
		switch k {
		case StackFrameRangesV1:
			expanded["stack-frame-ranges"] = true
		case StackOffsetExceptionsV1:
			expanded["stack-offset-exceptions"] = true
		}
	}
	selected := Select(Candidates(kind, original, id, recoverCmd), minimumSavings, expanded, cost)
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
	case StackFrameRangesV1, StackOffsetExceptionsV1:
		if kind == StackOffsetExceptionsV1 {
			return repeatStackFrames(original, pointer, true), true
		}
		return repeatStackFramesV1(original, pointer), true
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
