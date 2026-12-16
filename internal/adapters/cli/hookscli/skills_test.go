package hookscli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillsCLIAndMCP(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "skills")
	skillDir := filepath.Join(root, "postgres-tuning")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(`---
name: postgres-tuning
description: Optimize Postgres queries and vacuum settings.
---
## Indexes
Use partial indexes for skewed predicates.
## Vacuum
Tune autovacuum_vacuum_scale_factor for high-churn tables.
`), 0o644); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(tmp, "db.json")

	var out, errOut bytes.Buffer
	if err := Run(context.Background(), []string{"skills", "sync", "--roots", root, "--db", db}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Synced 1 skills") {
		t.Fatalf("unexpected sync output: %s", out.String())
	}

	out.Reset()
	if err := Run(context.Background(), []string{"skills", "search", "autovacuum", "--roots", root, "--db", db}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "postgres-tuning") || !strings.Contains(out.String(), "s2-vacuum") {
		t.Fatalf("unexpected search output: %s", out.String())
	}

	out.Reset()
	if err := Run(context.Background(), []string{"skills", "open", "postgres-tuning", "--nodes", "s2-vacuum", "--roots", root, "--db", db}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "autovacuum_vacuum_scale_factor") || strings.Contains(out.String(), "--- node: s1-indexes") {
		t.Fatalf("expected only s2-vacuum loaded, got:\n%s", out.String())
	}

	out.Reset()
	mcpReq := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"skill_open","arguments":{"skill":"postgres-tuning","nodes":["s1-indexes"]}}}` + "\n"
	if err := Run(context.Background(), []string{"skills", "mcp", "--roots", root, "--db", db}, strings.NewReader(mcpReq), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "partial indexes") {
		t.Fatalf("unexpected mcp output: %s", out.String())
	}
}

func TestSkillsMCPEvidenceWorkspaceRelative(t *testing.T) {
	tmp := t.TempDir()
	if err := os.Mkdir(filepath.Join(tmp, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(tmp)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"
	for _, dir := range []string{".", "sub", tmp} {
		var out bytes.Buffer
		if err := Run(context.Background(), []string{"skills", "mcp", "--evidence-workspace", dir},
			strings.NewReader(list), &out, nil); err != nil {
			t.Fatalf("%q: %v", dir, err)
		}
		if !strings.Contains(out.String(), "artifact_evidence") {
			t.Fatalf("%q: artifact_evidence not offered: %s", dir, out.String())
		}
	}
	for _, dir := range []string{"file.txt", "missing"} {
		err := Run(context.Background(), []string{"skills", "mcp", "--evidence-workspace", dir},
			strings.NewReader(list), &bytes.Buffer{}, nil)
		if err == nil {
			t.Fatalf("%q: expected error", dir)
		}
	}
}
