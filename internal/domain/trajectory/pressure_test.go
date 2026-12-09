package trajectory

import (
	"strings"
	"testing"
)

func TestPlanPressureAndCheckpoint_KeepWithoutMasking(t *testing.T) {
	turns := []Turn{
		{ID: "t1", Role: "user", Tokens: 100},
		{ID: "t2", Role: "tool", ToolOutput: "cmd ok\ninternal/domain/trajectory/pressure.go", ArtifactRef: "0123456789abcdef0123456789abcdef", Tokens: 200},
		{ID: "t3", Role: "assistant", Tokens: 100},
	}

	plan := PlanPressureAndCheckpoint(turns, PressurePolicy{
		MaskBudget: MaskBudget{
			Limit:        1000,
			Reserve:      200,
			KeepRecent:   1,
			MarkerTokens: map[string]int{"0123456789abcdef0123456789abcdef": 18},
		},
		UserIntent: "Implement pressure policy",
		NextStep:   "Run tests",
	})

	if plan.NeedsNativeCompaction {
		t.Fatalf("expected NeedsNativeCompaction=false, got true")
	}
	if plan.RecommendedAction != ActionKeep {
		t.Fatalf("expected action=%q, got %q", ActionKeep, plan.RecommendedAction)
	}
	if plan.ProviderMetrics.UnchangedPrefixTokens != 400 || plan.ProviderMetrics.EstimatedCacheReadTokens != 400 {
		t.Fatalf("unexpected cache read metrics: %+v", plan.ProviderMetrics)
	}
	if plan.ProviderMetrics.EstimatedCacheWriteTokens != 0 || plan.ProviderMetrics.BustEvents != 0 {
		t.Fatalf("expected zero cache write/busts, got %+v", plan.ProviderMetrics)
	}
	if plan.LocalMetrics != (LocalStoreMetrics{}) {
		t.Fatalf("expected LocalMetrics to remain separate/zero in domain planner, got %+v", plan.LocalMetrics)
	}
	if !strings.Contains(plan.RenderedCheckpoint, "internal/domain/trajectory/pressure.go") {
		t.Fatalf("expected manifest path in rendered checkpoint:\n%s", plan.RenderedCheckpoint)
	}
}

func TestPlanPressureAndCheckpoint_MaskingAndPreservesNegativeEvidence(t *testing.T) {
	ref1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	ref2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	turns := []Turn{
		{ID: "t1", Role: "user", Tokens: 100},
		{ID: "t2", Role: "tool", ToolOutput: "--- FAIL: TestRegression\nexit status 1\ninternal/app/foo.go", ArtifactRef: ref1, Tokens: 450},
		{ID: "t3", Role: "tool", ToolOutput: strings.Repeat("x", 1600), ArtifactRef: ref2, Tokens: 450},
		{ID: "t4", Role: "assistant", Tokens: 100},
	}

	plan := PlanPressureAndCheckpoint(turns, PressurePolicy{
		MaskBudget: MaskBudget{
			Limit:      1000,
			Reserve:    200,
			KeepRecent: 1,
			MarkerTokens: map[string]int{
				ref1: 20,
				ref2: 20,
			},
		},
		UserIntent:        "Fix failing test",
		HardConstraints:   []string{"Preserve negative evidence"},
		VerifiedDecisions: []string{"Budget masking enabled"},
		NextStep:          "Inspect TestRegression",
	})

	if plan.NeedsNativeCompaction {
		t.Fatalf("expected NeedsNativeCompaction=false after successful masking")
	}
	if plan.RecommendedAction != ActionMask {
		t.Fatalf("expected action=%q, got %q", ActionMask, plan.RecommendedAction)
	}
	if !plan.BudgetResult.Fits || plan.BudgetResult.MaskedCount == 0 {
		t.Fatalf("expected masking to fit, got %+v", plan.BudgetResult)
	}
	if plan.ProviderMetrics.BustEvents != 1 {
		t.Fatalf("expected 1 bust event when prefix is masked, got %d", plan.ProviderMetrics.BustEvents)
	}
	if plan.ProviderMetrics.UnchangedPrefixTokens != 550 {
		t.Fatalf("expected UnchangedPrefixTokens=550 (t1+t2 verbatim), got %d", plan.ProviderMetrics.UnchangedPrefixTokens)
	}
	if len(plan.Checkpoint.NegativeEvidence) == 0 {
		t.Fatalf("expected negative evidence preserved from pre-masked turns")
	}
	if !strings.Contains(plan.RenderedCheckpoint, "--- FAIL: TestRegression") {
		t.Fatalf("expected negative evidence in rendered checkpoint:\n%s", plan.RenderedCheckpoint)
	}
	if !strings.Contains(plan.RenderedCheckpoint, "hypercomp show "+ref1) {
		t.Fatalf("expected artifact ref in rendered checkpoint:\n%s", plan.RenderedCheckpoint)
	}
}

func TestPlanPressureAndCheckpoint_NativeCompactionHandoff(t *testing.T) {
	turns := []Turn{
		{ID: "t1", Role: "user", Tokens: 600},
		{ID: "t2", Role: "assistant", Tokens: 500},
	}

	plan := PlanPressureAndCheckpoint(turns, PressurePolicy{
		MaskBudget: MaskBudget{
			Limit:      1000,
			Reserve:    200,
			KeepRecent: 1,
		},
		UserIntent: "Large context",
		NextStep:   "Hand off to native compaction",
	})

	if !plan.NeedsNativeCompaction {
		t.Fatalf("expected NeedsNativeCompaction=true when masking cannot fit")
	}
	if plan.RecommendedAction != ActionNativeCompact {
		t.Fatalf("expected action=%q, got %q", ActionNativeCompact, plan.RecommendedAction)
	}

	// Also verify threshold-triggered handoff even when Fits=true.
	fitsPlan := PlanPressureAndCheckpoint(turns[:1], PressurePolicy{
		MaskBudget: MaskBudget{
			Limit:      1000,
			Reserve:    100,
			KeepRecent: 1,
		},
		NativeCompactionThreshold: 0.50,
	})
	if !fitsPlan.NeedsNativeCompaction || fitsPlan.RecommendedAction != ActionNativeCompact {
		t.Fatalf("expected threshold handoff to native compaction, got %+v", fitsPlan)
	}
}

func TestVerifyHeaderStability(t *testing.T) {
	prev := []string{
		"@hc-dict v1 a=alpha b=beta",
		"[hc:codec/v1/dict id=123]",
	}
	// Appending is stable.
	nextValid := []string{
		"@hc-dict v1 a=alpha b=beta",
		"[hc:codec/v1/dict id=123]",
		"new tail item",
	}
	if err := VerifyHeaderStability(prev, nextValid); err != nil {
		t.Fatalf("expected append-only prefix to pass, got %v", err)
	}

	// Mutating mid-prefix must fail.
	nextMutated := []string{
		"@hc-dict v1 a=alpha b=CHANGED",
		"[hc:codec/v1/dict id=123]",
	}
	if err := VerifyHeaderStability(prev, nextMutated); err == nil {
		t.Fatalf("expected mid-prefix mutation to fail")
	}

	// Truncating prefix must fail.
	if err := VerifyHeaderStability(prev, prev[:1]); err == nil {
		t.Fatalf("expected prefix truncation to fail")
	}
}
