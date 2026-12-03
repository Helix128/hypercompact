package compact

import (
	"math"
	"strings"
	"testing"
)

func TestCachePricingChangesScore(t *testing.T) {
	c := Candidate{Kind: "literal", Text: strings.Repeat("word ", 200), Recoverable: true, Verified: true}
	off := DefaultCostPolicy()
	off.ExpectedRemainingTurns = 0
	base, _ := off.Evaluate(c)
	if base.CacheReadSavings != 0 || base.CacheWritePremium != 0 {
		t.Fatalf("cache pricing should be off with K=0: %+v", base)
	}

	// Default: (3.125 + 4*0.25) / 2.5 = 1.65 uncached presentations per token.
	on, _ := DefaultCostPolicy().Evaluate(c)
	if want := 0.65 * float64(on.Text.Tokens); math.Abs(on.CacheWritePremium-want) > 1e-9 || on.CacheReadSavings != 0 {
		t.Fatalf("premium=%v savings=%v want premium %v", on.CacheWritePremium, on.CacheReadSavings, want)
	}
	if total(on) <= total(base) {
		t.Fatal("cache write premium did not raise the score")
	}

	// A cache write cheaper than uncached input yields net savings.
	many := DefaultCostPolicy()
	many.Pricing.CacheWritePer1M = 1 // (1 + 4*0.25) / 2.5 = 0.8
	cheap, _ := many.Evaluate(c)
	if cheap.CacheReadSavings <= 0 || cheap.CacheWritePremium != 0 || !validCosts(cheap) || total(cheap) >= total(base) {
		t.Fatalf("expected savings to lower the score: %+v", cheap)
	}
}

func TestNamedPricingProfilesUseBenchmarkRates(t *testing.T) {
	for _, tc := range []struct {
		name         string
		write, input float64
	}{
		{"claude-sonnet-5-5-5m", 2.50, 2}, {"claude-sonnet-5-5-1h", 4, 2},
		{"claude-opus-5-5-5m", 5, 4}, {"claude-opus-5-5-1h", 8, 4},
		{"gpt-6.2-sol-30m", 2.50, 2}, {"gpt-6.2-sol-12h", 5, 2},
	} {
		p, ok := NamedPricingProfile(tc.name)
		if !ok || p.CacheWritePer1M != tc.write || p.UncachedInputPer1M != tc.input || p.CachedReadPer1M != tc.input/20 {
			t.Errorf("%s: %+v ok=%v", tc.name, p, ok)
		}
	}
	// A longer TTL costs more to write, so with equal K it scores worse.
	short, _ := NamedPricingProfile("claude-sonnet-5-5-5m")
	long, _ := NamedPricingProfile("claude-sonnet-5-5-1h")
	c := Candidate{Kind: "literal", Text: "some tool output text", Recoverable: true, Verified: true}
	ps, pl := DefaultCostPolicy(), DefaultCostPolicy()
	ps.Pricing, pl.Pricing = short, long
	cs, _ := ps.Evaluate(c)
	cl, _ := pl.Evaluate(c)
	if total(cl) <= total(cs) {
		t.Fatalf("1h write should cost more than 5m: %v vs %v", total(cl), total(cs))
	}
}

// MinimumSavings is in raw tokens: with K=4 on claude 1h (f=2.2) a candidate
// saving 10 raw tokens clears a bar of 8, one saving 6 does not.
func TestMinimumSavingsIsRawTokensUnderCachePricing(t *testing.T) {
	pol := DefaultCostPolicy()
	pol.Pricing, _ = NamedPricingProfile("claude-sonnet-5-5-1h")
	pol.Pricing.FramingOverheadTokens = 0
	pol.ExpectedRemainingTurns = 4
	pol.MinimumSavings = 8
	pol.Approved = map[string]bool{"x": true}
	pol.Tokenizer = func(s string) (TokenCount, bool) { return TokenCount{Tokens: len(s)}, true }
	lit := Candidate{Kind: "literal", Text: strings.Repeat("a", 100), Recoverable: true, Verified: true}
	for _, tc := range []struct {
		saved int
		want  string
	}{{10, "x"}, {6, "literal"}} {
		cand := Candidate{Kind: "x", Text: strings.Repeat("a", 100-tc.saved), Recoverable: true, Verified: true}
		if got := SelectWithPolicy([]Candidate{lit, cand}, pol); got.Kind != tc.want {
			t.Errorf("saved %d raw tokens: got %q want %q", tc.saved, got.Kind, tc.want)
		}
	}
}
