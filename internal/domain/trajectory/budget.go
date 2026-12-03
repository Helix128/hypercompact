package trajectory

import (
	"math"
	"regexp"
)

var artifactID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type MaskBudget struct {
	Limit      int
	Reserve    int
	KeepRecent int
	// MarkerTokens includes only observations whose original is verified and
	// whose evidence policy permits omitting the entire observation.
	MarkerTokens map[string]int
}

type BudgetResult struct {
	MaskResult
	Fits bool
	// PrefixTurns is the number of initial turns retained verbatim.
	PrefixTurns int
}

// ApplyBudgetMasking frees only the headroom needed for the next request.
// Unknown counts and infeasible plans preserve history for native compaction.
func ApplyBudgetMasking(turns []Turn, budget MaskBudget) BudgetResult {
	unchanged := BudgetResult{MaskResult: MaskResult{Turns: turns}, PrefixTurns: len(turns)}
	before := 0
	for _, turn := range turns {
		if turn.Tokens <= 0 || turn.Tokens > math.MaxInt-before {
			return unchanged
		}
		before += turn.Tokens
	}
	unchanged.TokensBefore, unchanged.TokensAfter = before, before
	if budget.Limit <= 0 || budget.Reserve < 0 || budget.Reserve > budget.Limit || budget.KeepRecent < 1 {
		return unchanged
	}
	target := budget.Limit - budget.Reserve
	if before <= target {
		unchanged.Fits = true
		return unchanged
	}

	// Prefer the newest eligible turns to retain the longest existing prefix.
	out := append([]Turn(nil), turns...)
	current, count, prefix := before, 0, len(turns)
	for i := len(out) - budget.KeepRecent - 1; i >= 0 && current > target; i-- {
		t := &out[i]
		markerTokens := budget.MarkerTokens[t.ArtifactRef]
		if t.Role != "tool" || t.Masked || t.ToolOutput == "" || !artifactID.MatchString(t.ArtifactRef) ||
			markerTokens <= 0 || markerTokens >= t.Tokens {
			continue
		}
		current -= t.Tokens - markerTokens
		t.ToolOutput, t.Tokens, t.Masked = maskedMarker(t.ArtifactRef), markerTokens, true
		count++
		prefix = i
	}
	if current > target {
		return unchanged
	}
	return BudgetResult{
		MaskResult:  MaskResult{Turns: out, MaskedCount: count, EpochTriggered: true, TokensBefore: before, TokensAfter: current},
		Fits:        true,
		PrefixTurns: prefix,
	}
}
