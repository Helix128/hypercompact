package compact

import (
	"fmt"
	"math"
	"regexp"
)

// Candidate is a deterministic representation. Verified means the generating
// codec passed protected-invariant verification, not that an agent can use the view.
type Candidate struct {
	Kind        string `json:"kind"`
	Text        string `json:"text"`
	Recoverable bool   `json:"recoverable"`
	Verified    bool   `json:"verified"`
	Dictionary  string `json:"dictionary,omitempty"`
}

// Candidates evaluates representations in isolation from session replay.
// The caller must persist the original and view before presenting a reference.
func Candidates(kind, original, id, recoverCmd string) []Candidate {
	return CandidatesWithMicro(kind, original, id, recoverCmd, false)
}

// CandidatesWithMicro evaluates representations with optional micro-v1 emission.
func CandidatesWithMicro(kind, original, id, recoverCmd string, micro bool) []Candidate {
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	result := []Candidate{{Kind: "literal", Text: original, Recoverable: true, Verified: true}}
	if legacy := Compact(kind, original, id, recoverCmd); legacy != original {
		result = append(result, Candidate{Kind: "existing-fold", Text: legacy, Recoverable: true})
	}
	pointer := fmt.Sprintf("\n[recover: %s %s]", recoverCmd, id)
	switch kind {
	case "structured", "mcp":
		if tbl, ok := tableSchemaView(original, pointer); ok {
			result = append(result, Candidate{Kind: TableSchemaV1, Text: tbl, Recoverable: true, Verified: true})
		}
	case "search":
		if sg, ok := searchGroupedView(original, pointer); ok {
			result = append(result, Candidate{Kind: SearchGroupedV1, Text: sg, Recoverable: true, Verified: true})
		}
		if pp, ok := pathPrefixView(original, pointer); ok {
			result = append(result, Candidate{Kind: PathPrefixV1, Text: pp, Recoverable: true, Verified: true})
		}
	case "failing-test":
		if mt, ok := mixedTestsView(original, id, recoverCmd, pointer); ok {
			result = append(result, Candidate{Kind: MixedTestsV1, Text: mt, Recoverable: true, Verified: true})
		}
	case "test-summary":
		counts := testSummary.FindStringSubmatch(original)
		if counts != nil {
			result = append(result, Candidate{Kind: "terse", Text: "Tests: " + counts[1] + " passed, " + counts[2] + " failed." + pointer, Recoverable: true, Verified: true})
			if micro {
				result = append(result, Candidate{Kind: "micro-v1", Text: "T+" + counts[1] + " T-" + counts[2] + pointer, Recoverable: true, Verified: true,
					Dictionary: "Test summary v1. T+ followed by a decimal count means tests passed. T- followed by a decimal count means tests failed."})
			}
		}
	case "", "auto":
		if col, ok := diagnosticsColumnarView(original, pointer, true); ok {
			result = append(result, Candidate{Kind: DiagnosticsColumnarV1, Text: col, Recoverable: true, Verified: true})
		}
		if tbl, ok := tableSchemaView(original, pointer); ok {
			result = append(result, Candidate{Kind: TableSchemaV1, Text: tbl, Recoverable: true, Verified: true})
		}
		if sg, ok := searchGroupedView(original, pointer); ok {
			result = append(result, Candidate{Kind: SearchGroupedV1, Text: sg, Recoverable: true, Verified: true})
		}
		if mt, ok := mixedTestsView(original, id, recoverCmd, pointer); ok {
			result = append(result, Candidate{Kind: MixedTestsV1, Text: mt, Recoverable: true, Verified: true})
		}
		if pp, ok := pathPrefixView(original, pointer); ok {
			result = append(result, Candidate{Kind: PathPrefixV1, Text: pp, Recoverable: true, Verified: true})
		}
	}
	for i := 1; i < len(result); i++ {
		if result[i].Verified {
			result[i].Verified = VerifyProtectedInvariants(original, result[i].Text).Passed
		}
	}
	return result
}

var testSummary = regexp.MustCompile(`^The test suite ran ([0-9]+) tests successfully and ([0-9]+) tests failed\.\n?$`)

type TokenCount struct {
	Tokens    int
	Estimated bool
}

type Costs struct {
	// Text includes annotation and recovery pointer. Dictionary is charged separately.
	Text, Dictionary TokenCount
	ExpectedRecovery float64
	// RiskPenalty charges expected error/retry, recovery call overhead, latency,
	// and extra round-trip costs in uncached input token equivalents.
	RiskPenalty float64
	// Cache terms use uncached input token equivalents, derived from known
	// cache usage and rates or supplied as explicit scenario assumptions.
	CacheReadSavings  float64
	CacheWritePremium float64
}

// Select only considers externally approved kinds. Without a usable count or
// recovery estimate, the original wins. Callers supply any cache-adjusted
// dictionary and recovery costs via the cost function.
func Select(candidates []Candidate, minimumSavings float64, approved map[string]bool, cost func(Candidate) (Costs, bool)) Candidate {
	if len(candidates) == 0 {
		return Candidate{}
	}
	literal := candidates[0]
	if cost == nil || !nonnegativeFinite(minimumSavings) {
		return literal
	}
	base, ok := cost(literal)
	if !ok || !validCosts(base) {
		return literal
	}
	best, bestCost := literal, total(base)
	for _, c := range candidates[1:] {
		if !c.Verified || !c.Recoverable || !approved[c.Kind] {
			continue
		}
		current, ok := cost(c)
		if !ok || !validCosts(current) || current.Text.Tokens > base.Text.Tokens || total(current) >= bestCost ||
			total(base)-total(current) < minimumSavings {
			continue
		}
		best, bestCost = c, total(current)
	}
	return best
}

func total(c Costs) float64 {
	return float64(c.Text.Tokens) + float64(c.Dictionary.Tokens) - c.CacheReadSavings + c.CacheWritePremium + c.ExpectedRecovery + c.RiskPenalty
}

func validCosts(c Costs) bool {
	return c.Text.Tokens >= 0 && c.Dictionary.Tokens >= 0 &&
		nonnegativeFinite(c.ExpectedRecovery) && nonnegativeFinite(c.RiskPenalty) &&
		nonnegativeFinite(c.CacheWritePremium) && nonnegativeFinite(c.CacheReadSavings) &&
		c.CacheReadSavings <= float64(c.Text.Tokens)+float64(c.Dictionary.Tokens) &&
		nonnegativeFinite(total(c))
}

func nonnegativeFinite(value float64) bool {
	return value >= 0 && !math.IsInf(value, 0)
}
