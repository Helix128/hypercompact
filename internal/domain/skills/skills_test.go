package skills

import (
	"strings"
	"testing"
)

func TestParseSkillMarkdownAndCodeFences(t *testing.T) {
	raw := `---
name: deploy-k8s
description: >
  Deploy Kubernetes workloads safely
  with canary checks.
---

Intro paragraph before headings.

## Preflight Checks
Verify cluster context and dry-run diff.
` + "```bash\n## This comment inside code fence is NOT a heading\nkubectl apply --dry-run=client -f app.yaml\n```" + `

### Rollback Plan
Keep previous ReplicaSet revision ready.
`
	extras := []ExtraFile{
		{RelPath: "references/canary.md", Kind: "reference", Content: "Canary weights: 10% -> 50% -> 100%."},
		{RelPath: "scripts/rollout.sh", Kind: "script", Content: "#!/bin/sh\nkubectl rollout status deploy/app"},
	}

	doc := ParseSkillMarkdown("deploy-k8s", "/tmp/deploy-k8s/SKILL.md", "/tmp/deploy-k8s", raw, extras)
	if doc.Name != "deploy-k8s" {
		t.Fatalf("expected name deploy-k8s, got %q", doc.Name)
	}
	if !strings.Contains(doc.Description, "Deploy Kubernetes workloads safely with canary checks.") {
		t.Fatalf("unexpected description: %q", doc.Description)
	}
	if len(doc.Nodes) != 5 {
		t.Fatalf("expected 5 nodes (overview + 2 sections + 1 ref + 1 script), got %d", len(doc.Nodes))
	}
	if doc.Nodes[0].ID != "overview" {
		t.Fatalf("expected first node overview, got %q", doc.Nodes[0].ID)
	}
	if doc.Nodes[1].ID != "s1-preflight-checks" {
		t.Fatalf("expected second node s1-preflight-checks, got %q", doc.Nodes[1].ID)
	}
	if !strings.Contains(doc.Nodes[1].Content, "This comment inside code fence") {
		t.Fatalf("code fence content was split into separate heading")
	}
	if doc.Nodes[3].ID != "ref/references/canary.md" || doc.Nodes[4].ID != "script/scripts/rollout.sh" {
		t.Fatalf("unexpected extra nodes: %+v", doc.Nodes[3:])
	}
}

func TestSearchFullBodyAndSelectiveOpen(t *testing.T) {
	docA := ParseSkillMarkdown("db-migrator", "/a/SKILL.md", "/a", `---
name: db-migrator
description: Run database schema migrations.
---

## Overview
General migration guidelines.

## Zero-Downtime Backfill
Use pg_repack and batched advisory locks to avoid table rewrites.
`, []ExtraFile{
		{RelPath: "references/huge-appendix.md", Kind: "reference", Content: strings.Repeat("appendix detail line\n", 100)},
	})

	docB := ParseSkillMarkdown("git-helper", "/b/SKILL.md", "/b", `---
name: git-helper
description: Interactive rebase and branch cleanup.
---

## Rebase
Squash fixup commits cleanly.
`, nil)

	idx := Index{Version: 1, Skills: []SkillDoc{docA, docB}}

	// Query term ("pg_repack") only exists deep inside docA's section body, not in name/description.
	hits := Search(idx, "pg_repack advisory locks", 5)
	if len(hits) == 0 || hits[0].SkillID != "db-migrator" {
		t.Fatalf("expected db-migrator top hit for deep-body query, got %+v", hits)
	}

	res, err := OpenNodes(idx, "db-migrator", []string{"s1-zero-downtime-backfill"}, 0)
	if err != nil {
		t.Fatalf("OpenNodes error: %v", err)
	}
	if len(res.Loaded) != 1 || res.Loaded[0].ID != "s1-zero-downtime-backfill" {
		t.Fatalf("expected only requested node loaded, got %+v", res.Loaded)
	}
	if res.LoadedTokens >= res.TotalTokens {
		t.Fatalf("expected LoadedTokens (%d) < TotalTokens (%d)", res.LoadedTokens, res.TotalTokens)
	}
	if len(res.Remaining) == 0 {
		t.Fatalf("expected remaining outlines to be listed")
	}
}
