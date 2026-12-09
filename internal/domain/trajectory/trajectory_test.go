package trajectory

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestApplyEpochMasking_AppendOnlyBelowHighWatermark(t *testing.T) {
	turns := []Turn{
		{ID: "t1", Role: "user", ToolOutput: "", Tokens: 100},
		{ID: "t2", Role: "tool", ToolOutput: "long output 1", ArtifactRef: "art-1", Tokens: 200},
		{ID: "t3", Role: "tool", ToolOutput: "long output 2", ArtifactRef: "art-2", Tokens: 200},
		{ID: "t4", Role: "assistant", ToolOutput: "", Tokens: 90},
		{ID: "t5", Role: "tool", ToolOutput: "recent output", ArtifactRef: "art-3", Tokens: 100},
	}
	// Total = 690 < 0.70 * 1000 (700)
	origSnapshot := append([]Turn(nil), turns...)

	res := ApplyEpochMasking(turns, MaskConfig{Budget: 1000})
	if res.EpochTriggered {
		t.Fatalf("expected EpochTriggered=false below high watermark, got true")
	}
	if res.MaskedCount != 0 {
		t.Fatalf("expected MaskedCount=0, got %d", res.MaskedCount)
	}
	if res.TokensBefore != 690 || res.TokensAfter != 690 {
		t.Fatalf("unexpected token counts: before=%d after=%d", res.TokensBefore, res.TokensAfter)
	}
	if !reflect.DeepEqual(res.Turns, origSnapshot) {
		t.Fatalf("expected turns to remain unchanged below high watermark")
	}
}

func TestApplyEpochMasking_SingleEpochBatchToLowWatermark(t *testing.T) {
	turns := []Turn{
		{ID: "t1", Role: "user", ToolOutput: "", Tokens: 50},
		{ID: "t2", Role: "tool", ToolOutput: strings.Repeat("a", 800), ArtifactRef: "art-2", Tokens: 200},
		{ID: "t3", Role: "tool", ToolOutput: strings.Repeat("b", 800), ArtifactRef: "", Tokens: 200},
		{ID: "t4", Role: "tool", ToolOutput: strings.Repeat("c", 800), ArtifactRef: "art-4", Tokens: 200},
		// KeepRecentTurns = 4 starts here (t5..t8)
		{ID: "t5", Role: "assistant", ToolOutput: "", Tokens: 50},
		{ID: "t6", Role: "tool", ToolOutput: "recent-1", ArtifactRef: "art-6", Tokens: 100},
		{ID: "t7", Role: "tool", ToolOutput: "recent-2", ArtifactRef: "art-7", Tokens: 100},
		{ID: "t8", Role: "assistant", ToolOutput: "", Tokens: 50},
	}
	// Total = 950 >= 0.70 * 1000 (700); low watermark = 400.
	// Masking t2, t3, t4 drops tokens from 200 each to ~16, ~9, ~16 => 950 - 559 = 391 <= 400.
	res := ApplyEpochMasking(turns, MaskConfig{Budget: 1000})

	if !res.EpochTriggered {
		t.Fatalf("expected EpochTriggered=true at high watermark")
	}
	if res.MaskedCount != 3 {
		t.Fatalf("expected 3 masked turns, got %d", res.MaskedCount)
	}
	if res.TokensBefore != 950 {
		t.Fatalf("expected TokensBefore=950, got %d", res.TokensBefore)
	}
	if res.TokensAfter > 400 {
		t.Fatalf("expected TokensAfter <= 400 (low watermark), got %d", res.TokensAfter)
	}

	// Verify exact replacement markers.
	if res.Turns[1].ToolOutput != "[hypercompact: masked observation; recover: hypercomp show art-2]" || !res.Turns[1].Masked {
		t.Fatalf("unexpected masked t2: %+v", res.Turns[1])
	}
	if res.Turns[2].ToolOutput != "[hypercompact: masked observation]" || !res.Turns[2].Masked {
		t.Fatalf("unexpected masked t3: %+v", res.Turns[2])
	}
	if res.Turns[3].ToolOutput != "[hypercompact: masked observation; recover: hypercomp show art-4]" || !res.Turns[3].Masked {
		t.Fatalf("unexpected masked t4: %+v", res.Turns[3])
	}

	// Recent turns must remain untouched.
	for i := 4; i < len(res.Turns); i++ {
		if res.Turns[i].Masked {
			t.Fatalf("expected recent turn %s not to be masked", res.Turns[i].ID)
		}
	}

	// Caller input must not be mutated.
	if turns[1].Masked {
		t.Fatalf("expected input slice not to be mutated")
	}

	// Subsequent append-only turn below high watermark must NOT trigger sliding masking.
	next := append(res.Turns, Turn{ID: "t9", Role: "tool", ToolOutput: "new output", ArtifactRef: "art-9", Tokens: 100})
	res2 := ApplyEpochMasking(next, MaskConfig{Budget: 1000})
	if res2.EpochTriggered || res2.MaskedCount != 0 {
		t.Fatalf("expected append-only stability after epoch, got triggered=%v masked=%d", res2.EpochTriggered, res2.MaskedCount)
	}
}

func TestApplyEpochMasking_EdgeCases(t *testing.T) {
	// Fewer turns than KeepRecentTurns: nothing eligible to mask.
	short := []Turn{
		{ID: "t1", Role: "tool", ToolOutput: "big", Tokens: 800},
		{ID: "t2", Role: "tool", ToolOutput: "big", Tokens: 800},
	}
	res := ApplyEpochMasking(short, MaskConfig{Budget: 1000, KeepRecentTurns: 4})
	if res.EpochTriggered || res.MaskedCount != 0 {
		t.Fatalf("expected no masking when all turns are within KeepRecentTurns")
	}

	// Zero budget: no masking.
	resZero := ApplyEpochMasking(short, MaskConfig{Budget: 0})
	if resZero.EpochTriggered || resZero.MaskedCount != 0 {
		t.Fatalf("expected no masking for zero budget")
	}
}

func TestExtractMechanicalManifest(t *testing.T) {
	turns := []Turn{
		{
			ID:          "t1",
			ArtifactRef: "art-101",
			ToolOutput: `Modified internal/domain/trajectory/masking.go and go.mod
See https://example.com/docs/not-a-file for details.
Recover with hc-hooks show art-202`,
		},
		{
			ID: "t2",
			ToolOutput: `--- FAIL: TestApplyEpochMasking_EdgeCases
exit status 1
Repeated path internal/domain/trajectory/masking.go`,
		},
	}

	got := ExtractMechanicalManifest(turns)
	wantContains := []string{
		"hypercomp show art-101",
		"hc-hooks show art-202",
		"internal/domain/trajectory/masking.go",
		"go.mod",
		"exit status 1",
		"--- FAIL: TestApplyEpochMasking_EdgeCases",
	}

	joined := strings.Join(got, "\n")
	for _, want := range wantContains {
		if !strings.Contains(joined, want) {
			t.Errorf("manifest missing %q; got:\n%s", want, joined)
		}
	}

	// URLs must not be extracted as file paths.
	for _, item := range got {
		if strings.Contains(item, "example.com") {
			t.Errorf("unexpected URL in manifest: %q", item)
		}
	}

	// Dedup check: masking.go should appear once.
	count := 0
	for _, item := range got {
		if item == "internal/domain/trajectory/masking.go" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("expected deduplicated path count 1, got %d", count)
	}
}

func TestExtractNegativeEvidence(t *testing.T) {
	turns := []Turn{
		{
			ID: "t1",
			ToolOutput: `ok  hypercompact/internal/domain/policy  0.012s
exit status 0
0 errors found`,
		},
		{
			ID: "t2",
			ToolOutput: `[hypercompact: masked observation; recover: hc-hooks show art-1]
--- FAIL: TestBudgetGuard (0.01s)
    guard_test.go:42: expected 400, got 750
FAIL	hypercompact/internal/domain/trajectory	0.015s
error: compilation failed due to missing symbol
Command exited with code 2`,
		},
		{
			ID: "t3",
			ToolOutput: `--- FAIL: TestBudgetGuard (0.01s)
panic: runtime error: index out of range [3] with length 2`,
		},
	}

	got := ExtractNegativeEvidence(turns)
	want := []string{
		"--- FAIL: TestBudgetGuard (0.01s)",
		"FAIL\thypercompact/internal/domain/trajectory\t0.015s",
		"error: compilation failed due to missing symbol",
		"Command exited with code 2",
		"panic: runtime error: index out of range [3] with length 2",
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("negative evidence mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}
}

func TestCheckpointRender(t *testing.T) {
	cp := Checkpoint{
		UserIntent:        "Implement epoch masking and anchored checkpoints",
		HardConstraints:   []string{"Only touch internal/domain/trajectory/"},
		VerifiedDecisions: []string{"Use 0.70/0.40 watermarks"},
		ArtifactManifest:  []string{"internal/domain/trajectory/masking.go"},
		NegativeEvidence:  []string{"exit status 1"},
		NextStep:          "Run go test ./internal/domain/trajectory/...",
	}

	rendered1 := cp.Render()
	rendered2 := cp.Render()
	if rendered1 != rendered2 {
		t.Fatalf("expected deterministic Render output")
	}

	for _, section := range []string{
		"# Session Checkpoint",
		"## User Intent",
		"## Hard Constraints",
		"## Verified Decisions",
		"## Artifact Manifest",
		"## Negative Evidence",
		"## Next Step",
	} {
		if !strings.Contains(rendered1, section) {
			t.Errorf("rendered checkpoint missing section %q", section)
		}
	}
}

func TestPrecomputeAsync(t *testing.T) {
	turns := []Turn{
		{
			ID:          "t1",
			ArtifactRef: "art-55",
			ToolOutput:  "edited internal/domain/trajectory/checkpoint.go\nerror: test timeout",
		},
	}

	ctx := context.Background()
	ch := PrecomputeAsync(ctx, turns, func(ctx context.Context, in []Turn) (Checkpoint, error) {
		return Checkpoint{
			UserIntent: "Build trajectory package",
			NextStep:   "Verify tests",
		}, nil
	})

	// Mutate caller's slice immediately to ensure PrecomputeAsync copied it.
	turns[0].ToolOutput = "mutated"

	res := <-ch
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if res.Checkpoint.UserIntent != "Build trajectory package" {
		t.Fatalf("unexpected UserIntent: %q", res.Checkpoint.UserIntent)
	}
	if !strings.Contains(strings.Join(res.Checkpoint.ArtifactManifest, "\n"), "internal/domain/trajectory/checkpoint.go") {
		t.Fatalf("expected mechanical manifest to be merged, got %#v", res.Checkpoint.ArtifactManifest)
	}
	if !strings.Contains(strings.Join(res.Checkpoint.NegativeEvidence, "\n"), "error: test timeout") {
		t.Fatalf("expected negative evidence to be retained, got %#v", res.Checkpoint.NegativeEvidence)
	}
}

func TestPrecomputeAsync_ErrorPropagation(t *testing.T) {
	wantErr := errors.New("summarizer failed")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	ch := PrecomputeAsync(ctx, []Turn{{ID: "t1"}}, func(ctx context.Context, _ []Turn) (Checkpoint, error) {
		if ctx.Err() == nil {
			t.Fatalf("expected cancelled context")
		}
		return Checkpoint{}, wantErr
	})

	res := <-ch
	if !errors.Is(res.Err, wantErr) {
		t.Fatalf("expected error %v, got %v", wantErr, res.Err)
	}
}

func TestApplyBudgetMaskingPreservesPrefixAndUnapprovedEvidence(t *testing.T) {
	const older = "11111111111111111111111111111111"
	const newer = "22222222222222222222222222222222"
	turns := []Turn{
		{Role: "user", Tokens: 20},
		{Role: "tool", Tokens: 500, ToolOutput: "older", ArtifactRef: older},
		{Role: "tool", Tokens: 500, ToolOutput: "newer", ArtifactRef: newer},
		{Role: "tool", Tokens: 500, ToolOutput: "error: keep literal", ArtifactRef: "33333333333333333333333333333333"},
		{Role: "assistant", Tokens: 20},
	}
	budget := MaskBudget{Limit: 1700, Reserve: 100, KeepRecent: 1, MarkerTokens: map[string]int{older: 30, newer: 30}}
	if got := ApplyBudgetMasking(turns, budget); !got.Fits || !reflect.DeepEqual(turns, got.Turns) {
		t.Fatal("plan changed below capacity")
	}
	budget.Reserve = 400
	got := ApplyBudgetMasking(turns, budget)
	if !got.Fits || got.TokensAfter != 1070 || got.MaskedCount != 1 ||
		got.PrefixTurns != 2 || !got.Turns[2].Masked || got.Turns[3] != turns[3] || turns[2].Masked {
		t.Fatalf("unexpected feasible plan: %+v", got)
	}
	budget.Reserve = 1200
	got = ApplyBudgetMasking(turns, budget)
	if got.Fits || !reflect.DeepEqual(turns, got.Turns) || got.MaskedCount != 0 {
		t.Fatalf("infeasible plan must preserve history: %+v", got)
	}
}
