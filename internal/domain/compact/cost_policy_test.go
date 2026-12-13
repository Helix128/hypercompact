package compact

import (
	"math"
	"strings"
	"testing"
)

func TestEstimateTokensCalibrationAndSafetyMargin(t *testing.T) {
	if got := EstimateTokens(""); got.Tokens != 0 || !got.Estimated {
		t.Fatalf("empty estimate unexpected: %+v", got)
	}
	prose := "The quick brown fox jumps over the lazy dog in the park."
	jsonText := `{"id":12345,"status":"ok","items":[{"k":"v1"},{"k":"v2"}]}`
	numbers := "1001 2002 3003 4004 5005 6006 7007 8008 9009 1010"

	pEst := EstimateTokens(prose)
	jEst := EstimateTokens(jsonText)
	nEst := EstimateTokens(numbers)

	if !pEst.Estimated || !jEst.Estimated || !nEst.Estimated {
		t.Fatalf("expected Estimated=true on fallback estimates")
	}
	// JSON & digit-heavy text of similar byte length must not be cheaper per char than prose.
	if float64(jEst.Tokens)/float64(len(jsonText)) <= float64(pEst.Tokens)/float64(len(prose)) {
		t.Fatalf("expected JSON density >= prose density: json=%+v prose=%+v", jEst, pEst)
	}
	if float64(nEst.Tokens)/float64(len(numbers)) <= float64(pEst.Tokens)/float64(len(prose)) {
		t.Fatalf("expected numeric density >= prose density: numbers=%+v prose=%+v", nEst, pEst)
	}
}

func TestSelectWithPolicyRiskAndFraming(t *testing.T) {
	orig := strings.Repeat("internal/domain/compact/very_long_directory_path/file_a.go\n", 10)
	cands := Candidates("search", orig, "id1", "")

	policy := DefaultCostPolicy()
	policy.MinimumSavings = 5
	policy.Approved = map[string]bool{PathPrefixV1: true}

	// Without risk penalty, path-prefix should beat literal.
	got := SelectWithPolicy(cands, policy)
	if got.Kind != PathPrefixV1 {
		t.Fatalf("expected %s to be selected, got %q", PathPrefixV1, got.Kind)
	}

	// High error/retry + round-trip risk penalty must force fallback to literal.
	policy.RiskByKind[PathPrefixV1] = RiskPenalty{
		ExpectedErrorRate:       0.5,
		RetryInputTokens:        200,
		RetryOutputTokens:       50,
		RecoveryCallProbability: 0.5,
		RecoveryCallOverhead:    40,
		LatencyPenaltyTokens:    20,
		ExtraRoundTrips:         1,
	}
	gotRisky := SelectWithPolicy(cands, policy)
	if gotRisky.Kind != "literal" {
		t.Fatalf("expected literal fallback under high risk penalty, got %q", gotRisky.Kind)
	}

	// Invalid (NaN) risk penalty must fail open to literal.
	policy.RiskByKind[PathPrefixV1] = RiskPenalty{ExpectedErrorRate: math.NaN()}
	gotNaN := SelectWithPolicy(cands, policy)
	if gotNaN.Kind != "literal" {
		t.Fatalf("expected literal fallback on NaN risk, got %q", gotNaN.Kind)
	}
}

func TestPreferRepeatPricesRecoveryAndCache(t *testing.T) {
	policy := DefaultCostPolicy()
	policy.Tokenizer = func(text string) (TokenCount, bool) { return TokenCount{Tokens: len(text)}, true }
	normal := strings.Repeat("n", 100)
	repeat := strings.Repeat("r", 20)
	if !policy.PreferRepeat("auto", normal, repeat, strings.Repeat("o", 1600)) {
		t.Fatal("expected lifetime savings with baseline cache rates")
	}
	if policy.PreferRepeat("auto", normal, repeat, strings.Repeat("o", 3000)) {
		t.Fatal("high original recovery cost should keep normal view")
	}
	policy.Pricing.CacheWritePer1M = 0.5
	policy.Pricing.CachedReadPer1M = 0.05
	if policy.PreferRepeat("auto", normal, repeat, strings.Repeat("o", 1600)) {
		t.Fatal("lower cache rates should favor retaining the normal view")
	}
	policy.RiskByKind[TableSchemaV1] = RiskPenalty{LatencyPenaltyTokens: 100, ExtraRoundTrips: 1}
	if !policy.PreferRepeat(TableSchemaV1, normal, repeat, strings.Repeat("o", 1600)) {
		t.Fatal("expected the pinned codec's risk to affect the choice")
	}
}
