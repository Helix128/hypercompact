package skills

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
)

// Search ranks skills using BM25 over full-body text (Name*3 + Description*2 + Nodes*1)
// and returns compact Level-1 node outlines for progressive loading.
func Search(idx Index, query string, limit int) []SearchHit {
	if limit <= 0 {
		limit = 5
	}
	terms := tokenize(query)
	if len(idx.Skills) == 0 {
		return nil
	}

	if len(terms) == 0 {
		hits := make([]SearchHit, 0, min(limit, len(idx.Skills)))
		for i := 0; i < len(idx.Skills) && i < limit; i++ {
			doc := idx.Skills[i]
			hits = append(hits, SearchHit{
				SkillID:     doc.ID,
				Name:        doc.Name,
				Description: doc.Description,
				Score:       1.0,
				TotalTokens: doc.TotalTokens,
				Tree:        BuildOutline(doc),
			})
		}
		return hits
	}

	type docEntry struct {
		doc    SkillDoc
		tf     map[string]int
		length int
	}

	entries := make([]docEntry, 0, len(idx.Skills))
	df := make(map[string]int)
	totalLen := 0

	for _, doc := range idx.Skills {
		tf := make(map[string]int)
		addWeightedTokens(tf, doc.ID, 3)
		addWeightedTokens(tf, doc.Name, 3)
		addWeightedTokens(tf, doc.Description, 2)
		for _, n := range doc.Nodes {
			addWeightedTokens(tf, n.Title, 2)
			addWeightedTokens(tf, n.Content, 1)
		}
		docLen := 0
		for term, count := range tf {
			docLen += count
			df[term]++
		}
		totalLen += docLen
		entries = append(entries, docEntry{doc: doc, tf: tf, length: docLen})
	}

	avgLen := float64(totalLen) / math.Max(1, float64(len(entries)))
	const k1 = 1.5
	const b = 0.75
	nDocs := float64(len(entries))

	var hits []SearchHit
	for _, e := range entries {
		score := 0.0
		for _, term := range terms {
			freq := float64(e.tf[term])
			if freq == 0 {
				continue
			}
			docFreq := float64(df[term])
			idf := math.Log(1.0 + (nDocs-docFreq+0.5)/(docFreq+0.5))
			norm := freq + k1*(1.0-b+b*(float64(e.length)/avgLen))
			score += idf * (freq * (k1 + 1.0)) / norm
		}
		if score <= 0 {
			continue
		}
		hits = append(hits, SearchHit{
			SkillID:     e.doc.ID,
			Name:        e.doc.Name,
			Description: e.doc.Description,
			Score:       math.Round(score*1000) / 1000,
			TotalTokens: e.doc.TotalTokens,
			Tree:        BuildOutline(e.doc),
		})
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].SkillID < hits[j].SkillID
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// FindSkill resolves a skill by exact ID or case-insensitive Name.
func FindSkill(idx Index, skillRef string) (SkillDoc, bool) {
	target := strings.TrimSpace(skillRef)
	for _, doc := range idx.Skills {
		if doc.ID == target || strings.EqualFold(doc.Name, target) {
			return doc, true
		}
	}
	lower := strings.ToLower(target)
	for _, doc := range idx.Skills {
		if strings.ToLower(doc.ID) == lower {
			return doc, true
		}
	}
	return SkillDoc{}, false
}

// OpenNodes loads only the requested Level-2 modules from a skill (defaulting to overview + first 2 sections).
func OpenNodes(idx Index, skillRef string, nodeIDs []string, maxTokens int) (OpenResult, error) {
	doc, ok := FindSkill(idx, skillRef)
	if !ok {
		return OpenResult{}, fmt.Errorf("skill %q not found", skillRef)
	}

	wanted := make(map[string]bool)
	if len(nodeIDs) == 0 {
		// Default progressive bundle: overview + up to 2 sections (matches SkillsBench 2-3 module sweet spot).
		picked := 0
		for _, n := range doc.Nodes {
			if n.Kind == "section" {
				wanted[n.ID] = true
				picked++
				if picked >= 3 {
					break
				}
			}
		}
		if picked == 0 && len(doc.Nodes) > 0 {
			wanted[doc.Nodes[0].ID] = true
		}
	} else {
		for _, raw := range nodeIDs {
			id := strings.TrimSpace(raw)
			if id != "" {
				wanted[id] = true
			}
		}
	}

	var loaded []SkillNode
	var remaining []NodeOutline
	loadedTokens := 0

	for _, n := range doc.Nodes {
		if wanted[n.ID] && (maxTokens <= 0 || loadedTokens == 0 || loadedTokens+n.Tokens <= maxTokens) {
			loaded = append(loaded, n)
			loadedTokens += n.Tokens
			continue
		}
		remaining = append(remaining, NodeOutline{
			ID:      n.ID,
			Title:   n.Title,
			Kind:    n.Kind,
			Summary: n.Summary,
			Tokens:  n.Tokens,
		})
	}

	if len(loaded) == 0 && len(nodeIDs) > 0 {
		return OpenResult{}, fmt.Errorf("none of requested nodes %v found in skill %q", nodeIDs, doc.ID)
	}

	return OpenResult{
		SkillID:      doc.ID,
		Name:         doc.Name,
		Loaded:       loaded,
		LoadedTokens: loadedTokens,
		TotalTokens:  doc.TotalTokens,
		Remaining:    remaining,
	}, nil
}

// FormatSearchText renders concise search results and Level-1 node trees for agents/CLI.
func FormatSearchText(hits []SearchHit) string {
	if len(hits) == 0 {
		return "No matching skills found."
	}
	var b strings.Builder
	for i, h := range hits {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "[%s] %s (score=%.2f, total_tokens=%d)\n", h.SkillID, h.Name, h.Score, h.TotalTokens)
		if h.Description != "" {
			fmt.Fprintf(&b, "  desc: %s\n", h.Description)
		}
		b.WriteString("  tree:\n")
		for _, n := range h.Tree {
			fmt.Fprintf(&b, "    - %s [%s, ~%dt]: %s\n", n.ID, n.Kind, n.Tokens, n.Summary)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// FormatTreeText renders a single skill's Level-1 tree outline.
func FormatTreeText(doc SkillDoc) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] %s (total_tokens=%d, source=%s)\n", doc.ID, doc.Name, doc.TotalTokens, doc.SourcePath)
	if doc.Description != "" {
		fmt.Fprintf(&b, "desc: %s\n", doc.Description)
	}
	b.WriteString("nodes:\n")
	for _, n := range doc.Nodes {
		fmt.Fprintf(&b, "  - %s [%s, ~%dt] %s — %s\n", n.ID, n.Kind, n.Tokens, n.Title, n.Summary)
	}
	return strings.TrimRight(b.String(), "\n")
}

// FormatOpenText renders loaded Level-2 modules followed by compact outlines for remaining nodes.
func FormatOpenText(res OpenResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Skill: %s (%s) [loaded ~%d / %d tokens]\n", res.Name, res.SkillID, res.LoadedTokens, res.TotalTokens)
	for _, n := range res.Loaded {
		fmt.Fprintf(&b, "\n--- node: %s (%s, ~%dt) ---\n%s\n", n.ID, n.Title, n.Tokens, n.Content)
	}
	if len(res.Remaining) > 0 {
		b.WriteString("\n--- remaining nodes (call skill_open with nodes=[...]) ---\n")
		for _, r := range res.Remaining {
			fmt.Fprintf(&b, "- %s [%s, ~%dt]: %s\n", r.ID, r.Kind, r.Tokens, r.Summary)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func addWeightedTokens(tf map[string]int, text string, weight int) {
	for _, tok := range tokenize(text) {
		tf[tok] += weight
	}
}

func tokenize(s string) []string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() >= 2 {
			tokens = append(tokens, cur.String())
		}
		cur.Reset()
	}
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}
