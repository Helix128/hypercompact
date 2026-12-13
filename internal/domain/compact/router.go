package compact

import (
	"fmt"
	"math"
)

// ExistingFold is the kind of the legacy structural fold candidate. It is
// selectable only after VerifyProtectedInvariants passes for the specific output.
const ExistingFold = "existing-fold"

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
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	result := []Candidate{{Kind: "literal", Text: original, Recoverable: true, Verified: true}}
	if legacy := Compact(kind, original, id, recoverCmd); legacy != original {
		result = append(result, Candidate{Kind: ExistingFold, Text: legacy, Recoverable: true, Verified: true})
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
	if candidate, ok := structuralCandidate(kind, original, id, recoverCmd); ok {
		result = append(result, candidate)
	}
	return result
}

func structuralCandidate(kind, original, id, recoverCmd string) (Candidate, bool) {
	if kind == "" || kind == "auto" {
		// The complete-suite parser proves the passing-row grammar and preserves
		// identifiers in order, including those encoded as ranges.
		if view, ok := PassingGroups(original, id, recoverCmd); ok && compactEnough(original, view) {
			return Candidate{Kind: PassingGroupsV1, Text: view, Recoverable: true, Verified: true}, true
		}
	}
	switch kind {
	case "", "auto", "structured", "mcp":
		if view, ok := JSONColumns(original, id, recoverCmd); ok && VerifyProtectedInvariants(original, view).Passed {
			return Candidate{Kind: JSONColumnsV1, Text: view, Recoverable: true, Verified: true}, true
		}
	}
	return Candidate{}, false
}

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
	// existing-fold is only a fallback: it is considered when no codec/v1 candidate
	// clears the savings bar, so a usable codec keeps its behavior and a useless one
	// cannot force the literal output.
	pick := func(fallback bool) Candidate {
		best, bestCost := literal, total(base)
		for _, c := range candidates[1:] {
			if !c.Verified || !c.Recoverable || !approved[c.Kind] || (c.Kind == ExistingFold) != fallback {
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
	if best := pick(false); best.Kind != literal.Kind {
		return best
	}
	return pick(true)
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
