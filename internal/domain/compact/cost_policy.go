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

// cacheFactor returns the lifetime cost of one entry token in single-uncached-
// presentation equivalents: one cache write plus turns cached reads, over the
// uncached rate. It is 0 (disabled) unless all rates and turns are set.
func (p PricingProfile) cacheFactor(turns float64) float64 {
	if turns <= 0 || p.UncachedInputPer1M <= 0 || p.CacheWritePer1M <= 0 || p.CachedReadPer1M <= 0 {
		return 0
	}
	return (p.CacheWritePer1M + turns*p.CachedReadPer1M) / p.UncachedInputPer1M
}

// Standard rates checked 2026-12-02, copied from tests/benchmark_costs.py.
// Cache writes differ by TTL: Claude 5m/1h, GPT 30m/12h.
var namedProfiles = map[string]PricingProfile{
	"claude-sonnet-5-5-5m": {Name: "claude-sonnet-5-5-5m", UncachedInputPer1M: 2, CachedReadPer1M: 0.10, CacheWritePer1M: 2.50, OutputPer1M: 10, FramingOverheadTokens: 12},
	"claude-sonnet-5-5-1h": {Name: "claude-sonnet-5-5-1h", UncachedInputPer1M: 2, CachedReadPer1M: 0.10, CacheWritePer1M: 4, OutputPer1M: 10, FramingOverheadTokens: 12},
	"claude-opus-5-5-5m":   {Name: "claude-opus-5-5-5m", UncachedInputPer1M: 4, CachedReadPer1M: 0.20, CacheWritePer1M: 5, OutputPer1M: 20, FramingOverheadTokens: 12},
	"claude-opus-5-5-1h":   {Name: "claude-opus-5-5-1h", UncachedInputPer1M: 4, CachedReadPer1M: 0.20, CacheWritePer1M: 8, OutputPer1M: 20, FramingOverheadTokens: 12},
	"gpt-6.2-sol-30m":      {Name: "gpt-6.2-sol-30m", UncachedInputPer1M: 2, CachedReadPer1M: 0.10, CacheWritePer1M: 2.50, OutputPer1M: 10, FramingOverheadTokens: 12},
	"gpt-6.2-sol-12h":      {Name: "gpt-6.2-sol-12h", UncachedInputPer1M: 2, CachedReadPer1M: 0.10, CacheWritePer1M: 5, OutputPer1M: 10, FramingOverheadTokens: 12},
}

// NamedPricingProfile returns a built-in profile such as "claude-sonnet-5-5-1h".
func NamedPricingProfile(name string) (PricingProfile, bool) {
	p, ok := namedProfiles[name]
	return p, ok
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
	Pricing PricingProfile
	// ExpectedRemainingTurns (K) is how many later turns re-read each admitted
	// token from cache. Entry price is one cache write plus K cached reads.
	// Zero disables cache pricing.
	ExpectedRemainingTurns float64
	MinimumSavings         float64
	Approved               map[string]bool
	RiskByKind             map[string]RiskPenalty
	Tokenizer              func(string) (TokenCount, bool)
}

// RepeatResultV1 is the cost-policy kind for a session-local reference to an identical result.
const RepeatResultV1 = "codec/v1/repeat-result"

// DefaultCostPolicy returns the baseline pricing and approves the v1 codecs.
func DefaultCostPolicy() CostPolicy {
	approved := AllCodecKindsV1()
	approved[RepeatResultV1] = true
	return CostPolicy{
		Pricing:                DefaultPricingProfile(),
		ExpectedRemainingTurns: 4,
		MinimumSavings:         8,
		Approved:               approved,
		RiskByKind:             map[string]RiskPenalty{},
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

	costs := Costs{
		Text:        textTokens,
		Dictionary:  dictTokens,
		RiskPenalty: risk,
	}
	// Net lifetime cache cost of the admitted tokens relative to one uncached
	// presentation; exactly one of premium or savings is nonzero.
	if f := p.Pricing.cacheFactor(p.ExpectedRemainingTurns); f > 0 {
		net := float64(textTokens.Tokens+dictTokens.Tokens) * (f - 1)
		if net >= 0 {
			costs.CacheWritePremium = net
		} else {
			costs.CacheReadSavings = -net
		}
	}
	return costs, true
}

// SelectWithPolicy selects the lowest-cost verified, approved candidate under
// the given CostPolicy, falling back to literal if none meets MinimumSavings.
// MinimumSavings is in raw tokens; Evaluate scales totals by the cache factor
// f, so the threshold is scaled by f too to keep its meaning when K > 0.
func SelectWithPolicy(candidates []Candidate, policy CostPolicy) Candidate {
	minimum := policy.MinimumSavings
	if f := policy.Pricing.cacheFactor(policy.ExpectedRemainingTurns); f > 0 {
		minimum *= f
	}
	return Select(candidates, minimum, policy.Approved, policy.Evaluate)
}

// PreferRepeat compares a short repeat reference to the normal folded view.
func (p CostPolicy) PreferRepeat(normalKind, normal, repeat, original string) bool {
	if !p.Approved[RepeatResultV1] || len(repeat) >= len(normal) {
		return false
	}
	if !strings.HasPrefix(normalKind, "codec/") {
		normalKind = ExistingFold
	}
	candidates := []Candidate{
		{Kind: normalKind, Text: normal, Recoverable: true, Verified: true},
		{Kind: RepeatResultV1, Text: repeat, Recoverable: true, Verified: true},
	}
	minimum := p.MinimumSavings
	if f := p.Pricing.cacheFactor(p.ExpectedRemainingTurns); f > 0 {
		minimum *= f
	}
	payload, _ := p.Evaluate(Candidate{Kind: "literal", Text: original, Recoverable: true, Verified: true})
	selected := Select(candidates, minimum, p.Approved, func(c Candidate) (Costs, bool) {
		costs, ok := p.Evaluate(c)
		if c.Kind == RepeatResultV1 {
			// shortcut: assume a 5% incremental uncached recovery rate and 16 output tokens until measured.
			costs.ExpectedRecovery = 0.05 * (float64(payload.Text.Tokens+p.Pricing.FramingOverheadTokens) + 16*p.Pricing.outputToInputRatio())
		}
		return costs, ok
	})
	return selected.Kind == RepeatResultV1
}
