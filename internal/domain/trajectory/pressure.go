package trajectory

import (
	"fmt"
	"strings"
)

const (
	ActionKeep          = "keep"
	ActionMask          = "mask"
	ActionNativeCompact = "native_compact"
)

// ProviderPrefixMetrics tracks provider-side KV prefix cache reuse and bust events.
// It is intentionally separate from LocalStoreMetrics.
type ProviderPrefixMetrics struct {
	UnchangedPrefixTokens     int `json:"unchanged_prefix_tokens"`
	EstimatedCacheReadTokens  int `json:"estimated_cache_read_tokens"`
	EstimatedCacheWriteTokens int `json:"estimated_cache_write_tokens"`
	BustEvents                int `json:"bust_events"`
}

// LocalStoreMetrics tracks local session store access separately from provider cache reuse.
type LocalStoreMetrics struct {
	Reads        int   `json:"reads"`
	Hits         int   `json:"hits"`
	BytesScanned int64 `json:"bytes_scanned"`
}

// PressurePolicy configures adaptive trajectory pressure management and checkpointing.
type PressurePolicy struct {
	MaskBudget                MaskBudget
	UserIntent                string
	HardConstraints           []string
	VerifiedDecisions         []string
	NextStep                  string
	NativeCompactionThreshold float64
}

// PressurePlan is the coordinated output of budget masking, anchored checkpointing,
// native compaction handoff, and provider prefix cache telemetry.
type PressurePlan struct {
	BudgetResult          BudgetResult
	Checkpoint            Checkpoint
	RenderedCheckpoint    string
	NeedsNativeCompaction bool
	RecommendedAction     string
	ProviderMetrics       ProviderPrefixMetrics
	LocalMetrics          LocalStoreMetrics
}

// PlanPressureAndCheckpoint coordinates ApplyBudgetMasking, anchored Checkpoint
// extraction/rendering, and explicit native-compaction handoff.
func PlanPressureAndCheckpoint(turns []Turn, policy PressurePolicy) PressurePlan {
	res := ApplyBudgetMasking(turns, policy.MaskBudget)

	unchangedTokens := 0
	for i := 0; i < res.PrefixTurns && i < len(res.Turns); i++ {
		if res.Turns[i].Tokens > 0 {
			unchangedTokens += res.Turns[i].Tokens
		}
	}
	cacheWrite := res.TokensAfter - unchangedTokens
	if cacheWrite < 0 {
		cacheWrite = 0
	}
	bustEvents := 0
	if res.EpochTriggered && res.MaskedCount > 0 {
		bustEvents = 1
	}

	cp := Checkpoint{
		UserIntent:        policy.UserIntent,
		HardConstraints:   append([]string(nil), policy.HardConstraints...),
		VerifiedDecisions: append([]string(nil), policy.VerifiedDecisions...),
		ArtifactManifest:  ExtractMechanicalManifest(turns),
		NegativeEvidence:  ExtractNegativeEvidence(turns),
		NextStep:          policy.NextStep,
	}

	needsNative := !res.Fits
	if !needsNative && policy.NativeCompactionThreshold > 0 && policy.NativeCompactionThreshold <= 1 && policy.MaskBudget.Limit > 0 {
		if float64(res.TokensAfter) > policy.NativeCompactionThreshold*float64(policy.MaskBudget.Limit) {
			needsNative = true
		}
	}

	action := ActionKeep
	if needsNative {
		action = ActionNativeCompact
	} else if res.MaskedCount > 0 {
		action = ActionMask
	}

	return PressurePlan{
		BudgetResult:          res,
		Checkpoint:            cp,
		RenderedCheckpoint:    cp.Render(),
		NeedsNativeCompaction: needsNative,
		RecommendedAction:     action,
		ProviderMetrics: ProviderPrefixMetrics{
			UnchangedPrefixTokens:     unchangedTokens,
			EstimatedCacheReadTokens:  unchangedTokens,
			EstimatedCacheWriteTokens: cacheWrite,
			BustEvents:                bustEvents,
		},
	}
}

// VerifyHeaderStability verifies that a sequence of prefix headers, markers, or
// dictionaries remains byte-identical across turns (append-only, no mid-prefix mutation).
func VerifyHeaderStability(prevPrefix, nextPrefix []string) error {
	if len(nextPrefix) < len(prevPrefix) {
		return fmt.Errorf("prefix truncated from %d to %d items", len(prevPrefix), len(nextPrefix))
	}
	for i := range prevPrefix {
		if prevPrefix[i] != nextPrefix[i] {
			return fmt.Errorf("header/dictionary mutated mid-prefix at index %d (prev=%q, next=%q)", i, truncateForErr(prevPrefix[i]), truncateForErr(nextPrefix[i]))
		}
	}
	return nil
}

func truncateForErr(s string) string {
	const limit = 64
	s = strings.ReplaceAll(s, "\n", "\\n")
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "..."
}
