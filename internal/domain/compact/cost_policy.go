package compact

import (
	"math"
	"strings"
	"unicode"
)

// EstimateTokens provides a calibrated fallback token estimator when an exact
// tokenizer is unavailable. It applies separate heuristics for prose,
// code/punctuation, JSON structure, and numbers, plus a conservative safety
// margin so candidate costs are not underestimated relative to literal text.
func EstimateTokens(text string) TokenCount {
	if text == "" {
		return TokenCount{Tokens: 0, Estimated: true}
	}

	var proseRunes, digitRunes, punctRunes, jsonRunes, otherRunes float64
	for _, r := range text {
		switch {
		case r == '{' || r == '}' || r == '[' || r == ']' || r == '"' || r == ':':
			jsonRunes++
		case unicode.IsDigit(r):
			digitRunes++
		case unicode.IsLetter(r) || r == ' ' || r == '\t':
			proseRunes++
		case unicode.IsPunct(r) || unicode.IsSymbol(r) || r == '\n' || r == '\r':
			punctRunes++
		default:
			otherRunes++
		}
	}

	// Calibrated chars-per-token denominators per class.
	raw := proseRunes/3.8 + digitRunes/2.2 + jsonRunes/1.6 + punctRunes/1.9 + otherRunes/1.4

	// Apply a 12% conservative safety margin for fallback estimation.
	trimmed := strings.TrimSpace(text)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		raw *= 1.15
	} else {
		raw *= 1.12
	}

	tokens := int(math.Ceil(raw))
	if tokens < 1 {
		tokens = 1
	}
	return TokenCount{Tokens: tokens, Estimated: true}
}

// PricingProfile models provider token rates (USD per 1M tokens) and per-turn
// framing overhead in tokens.
type PricingProfile struct {
	Name                  string
	UncachedInputPer1M    float64
	CachedReadPer1M       float64
	CacheWritePer1M       float64
	OutputPer1M           float64
	FramingOverheadTokens int
}

// DefaultPricingProfile returns a conservative baseline pricing profile.
func DefaultPricingProfile() PricingProfile {
	return PricingProfile{
		Name:                  "default",
		UncachedInputPer1M:    2.50,
		CachedReadPer1M:       0.25,
		CacheWritePer1M:       3.125,
		OutputPer1M:           10.00,
		FramingOverheadTokens: 12,
	}
}

func (p PricingProfile) outputToInputRatio() float64 {
	if p.UncachedInputPer1M <= 0 || p.OutputPer1M <= 0 {
		return 4.0
	}
	return p.OutputPer1M / p.UncachedInputPer1M
}

// RiskPenalty captures expected error/retry cost, recovery call overhead,
// latency penalty, and extra round-trip cost for a representation.
type RiskPenalty struct {
	ExpectedErrorRate       float64
	RetryInputTokens        float64
	RetryOutputTokens       float64
	RecoveryCallProbability float64
	RecoveryCallOverhead    float64
	LatencyPenaltyTokens    float64
	ExtraRoundTrips         float64
}

// TotalTokens converts the risk penalty into uncached input token equivalents.
func (r RiskPenalty) TotalTokens(p PricingProfile) float64 {
	if !nonnegativeFinite(r.ExpectedErrorRate) ||
		!nonnegativeFinite(r.RetryInputTokens) ||
		!nonnegativeFinite(r.RetryOutputTokens) ||
		!nonnegativeFinite(r.RecoveryCallProbability) ||
		!nonnegativeFinite(r.RecoveryCallOverhead) ||
		!nonnegativeFinite(r.LatencyPenaltyTokens) ||
		!nonnegativeFinite(r.ExtraRoundTrips) {
		return math.Inf(1)
	}
	errorCost := r.ExpectedErrorRate * (r.RetryInputTokens + r.RetryOutputTokens*p.outputToInputRatio())
	recoveryCost := r.RecoveryCallProbability * (r.RecoveryCallOverhead + float64(p.FramingOverheadTokens))
	roundTripCost := r.ExtraRoundTrips * (r.LatencyPenaltyTokens + float64(p.FramingOverheadTokens))
	return errorCost + recoveryCost + roundTripCost
}

// CostPolicy governs token estimation, provider framing/pricing, and risk
// penalties when selecting among candidate representations.
type CostPolicy struct {
	Pricing        PricingProfile
	MinimumSavings float64
	Approved       map[string]bool
	RiskByKind     map[string]RiskPenalty
	Tokenizer      func(string) (TokenCount, bool)
}

// DefaultCostPolicy returns a fail-safe cost policy with all v1 codecs
// requiring explicit approval by the caller.
func DefaultCostPolicy() CostPolicy {
	return CostPolicy{
		Pricing:        DefaultPricingProfile(),
		MinimumSavings: 8,
		Approved:       AllCodecKindsV1(),
		RiskByKind:     map[string]RiskPenalty{},
	}
}

// Evaluate computes Costs for a candidate under the policy.
func (p CostPolicy) Evaluate(c Candidate) (Costs, bool) {
	if !c.Recoverable || !c.Verified {
		return Costs{}, false
	}
	count := EstimateTokens
	if p.Tokenizer != nil {
		count = func(s string) TokenCount {
			if tc, ok := p.Tokenizer(s); ok && tc.Tokens >= 0 {
				return tc
			}
			return EstimateTokens(s)
		}
	}

	textTokens := count(c.Text)
	if c.Kind != "literal" && p.Pricing.FramingOverheadTokens > 0 {
		textTokens.Tokens += p.Pricing.FramingOverheadTokens
	}
	var dictTokens TokenCount
	if c.Dictionary != "" {
		dictTokens = count(c.Dictionary)
	}

	var risk float64
	if rp, ok := p.RiskByKind[c.Kind]; ok {
		risk = rp.TotalTokens(p.Pricing)
	}

	return Costs{
		Text:        textTokens,
		Dictionary:  dictTokens,
		RiskPenalty: risk,
	}, true
}

// SelectWithPolicy selects the lowest-cost verified, approved candidate under
// the given CostPolicy, falling back to literal if none meets MinimumSavings.
func SelectWithPolicy(candidates []Candidate, policy CostPolicy) Candidate {
	return Select(candidates, policy.MinimumSavings, policy.Approved, policy.Evaluate)
}
