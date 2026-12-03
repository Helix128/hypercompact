// routerprobe exposes the experimental codec to the local benchmark only.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"hypercompact/internal/domain/compact"
	"hypercompact/internal/domain/trajectory"
)

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "persist" {
		return persistCandidates()
	}
	if len(os.Args) == 2 && os.Args[1] == "select" {
		return selectCandidates()
	}
	if len(os.Args) == 2 && os.Args[1] == "invariants" {
		var pairs []struct{ Original, View string }
		if err := json.NewDecoder(os.Stdin).Decode(&pairs); err != nil {
			return err
		}
		reports := make([]compact.InvariantReport, 0, len(pairs))
		for _, p := range pairs {
			reports = append(reports, compact.VerifyProtectedInvariants(p.Original, p.View))
		}
		return json.NewEncoder(os.Stdout).Encode(reports)
	}
	if len(os.Args) == 2 && os.Args[1] == "estimate" {
		var texts []string
		if err := json.NewDecoder(os.Stdin).Decode(&texts); err != nil {
			return err
		}
		counts := make([]compact.TokenCount, 0, len(texts))
		for _, t := range texts {
			counts = append(counts, compact.EstimateTokens(t))
		}
		return json.NewEncoder(os.Stdout).Encode(counts)
	}
	if len(os.Args) == 2 && os.Args[1] == "policy" {
		var trials []struct {
			Candidates     []compact.Candidate
			MinimumSavings float64
			Approved       map[string]bool
			RiskByKind     map[string]compact.RiskPenalty
		}
		if err := json.NewDecoder(os.Stdin).Decode(&trials); err != nil {
			return err
		}
		out := make([]struct {
			Selected string `json:"selected"`
			Verified bool   `json:"verified"`
		}, 0, len(trials))
		for _, t := range trials {
			pol := compact.DefaultCostPolicy()
			pol.MinimumSavings = t.MinimumSavings
			if t.Approved != nil {
				pol.Approved = t.Approved
			}
			if t.RiskByKind != nil {
				pol.RiskByKind = t.RiskByKind
			}
			winner := compact.SelectWithPolicy(t.Candidates, pol)
			out = append(out, struct {
				Selected string `json:"selected"`
				Verified bool   `json:"verified"`
			}{Selected: winner.Kind, Verified: winner.Verified})
		}
		return json.NewEncoder(os.Stdout).Encode(out)
	}
	if len(os.Args) == 2 && os.Args[1] == "checkpoint" {
		var trials []struct {
			Turns  []trajectory.Turn
			Policy trajectory.PressurePolicy
		}
		if err := json.NewDecoder(os.Stdin).Decode(&trials); err != nil {
			return err
		}
		plans := make([]trajectory.PressurePlan, 0, len(trials))
		for _, tr := range trials {
			plans = append(plans, trajectory.PlanPressureAndCheckpoint(tr.Turns, tr.Policy))
		}
		return json.NewEncoder(os.Stdout).Encode(plans)
	}
	if len(os.Args) == 2 && os.Args[1] == "pressure" {
		var trials []struct {
			Turns  []trajectory.Turn
			Budget trajectory.MaskBudget
		}
		if err := json.NewDecoder(os.Stdin).Decode(&trials); err != nil {
			return err
		}
		type comparison struct {
			Budget    trajectory.BudgetResult
			Watermark trajectory.MaskResult
		}
		results := make([]comparison, 0, len(trials))
		for _, trial := range trials {
			results = append(results, comparison{
				Budget: trajectory.ApplyBudgetMasking(trial.Turns, trial.Budget),
				Watermark: trajectory.ApplyEpochMasking(trial.Turns, trajectory.MaskConfig{
					Budget: trial.Budget.Limit, KeepRecentTurns: trial.Budget.KeepRecent,
				}),
			})
		}
		return json.NewEncoder(os.Stdout).Encode(results)
	}
	var fixtures []struct{ Kind, Original string }
	if err := json.NewDecoder(os.Stdin).Decode(&fixtures); err != nil {
		return err
	}
	result := make([][]compact.Candidate, 0, len(fixtures))
	for _, f := range fixtures {
		result = append(result, compact.Candidates(f.Kind, f.Original, "beac15e73ade09bf957a012e05b5453a", ""))
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func selectCandidates() error {
	var trials []struct {
		Candidates     []compact.Candidate
		Costs          map[string]compact.Costs
		Approved       map[string]bool
		MinimumSavings float64
	}
	if err := json.NewDecoder(os.Stdin).Decode(&trials); err != nil {
		return err
	}
	selected := make([]string, 0, len(trials))
	for _, t := range trials {
		winner := compact.Select(t.Candidates, t.MinimumSavings, t.Approved, func(c compact.Candidate) (compact.Costs, bool) {
			cost, ok := t.Costs[c.Kind]
			return cost, ok
		})
		selected = append(selected, winner.Kind)
	}
	return json.NewEncoder(os.Stdout).Encode(selected)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
