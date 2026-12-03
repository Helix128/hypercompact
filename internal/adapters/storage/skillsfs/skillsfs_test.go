package skillsfs

import (
	"os"
	"path/filepath"
	"testing"

	"hypercompact/internal/domain/skills"
)

func writeSkillBundle(t *testing.T, root, name, body string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(dir, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "references", "guide.md"), []byte("Reference details for "+name), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestIncrementalSyncAndVaultRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	skillsRoot := filepath.Join(tmp, "claude-skills")
	vaultDir := filepath.Join(tmp, "vault")
	dbPath := filepath.Join(tmp, "cache", "skills-index.json")

	writeSkillBundle(t, skillsRoot, "hypercompact", "---\nname: hypercompact\ndescription: Core token discipline.\n---\n## Rules\nKeep output concise.\n")
	writeSkillBundle(t, skillsRoot, "sql-tuning", "---\nname: sql-tuning\ndescription: Tune Postgres queries.\n---\n## Indexes\nCheck EXPLAIN ANALYZE.\n")

	// 1. Initial sync
	idx1, st1, err := Sync(dbPath, []string{skillsRoot, vaultDir})
	if err != nil {
		t.Fatal(err)
	}
	if st1.Total != 2 || st1.Added != 2 {
		t.Fatalf("unexpected initial sync stats: %+v", st1)
	}

	// 2. Unchanged resync should reuse both
	_, st2, err := Sync(dbPath, []string{skillsRoot, vaultDir})
	if err != nil {
		t.Fatal(err)
	}
	if st2.Reused != 2 || st2.Updated != 0 || st2.Added != 0 {
		t.Fatalf("expected 2 reused on resync, got %+v", st2)
	}

	// 3. Modify sql-tuning -> 1 reused, 1 updated
	if err := os.WriteFile(filepath.Join(skillsRoot, "sql-tuning", "SKILL.md"), []byte("---\nname: sql-tuning\ndescription: Tune Postgres queries.\n---\n## Indexes\nCheck EXPLAIN ANALYZE buffers.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, st3, err := Sync(dbPath, []string{skillsRoot, vaultDir})
	if err != nil {
		t.Fatal(err)
	}
	if st3.Reused != 1 || st3.Updated != 1 {
		t.Fatalf("expected 1 reused + 1 updated, got %+v", st3)
	}

	// 4. Vault moves sql-tuning, keeps hypercompact
	vrep, err := Vault(vaultDir, []string{skillsRoot, vaultDir}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(vrep.Moved) != 1 || vrep.Moved[0].Name != "sql-tuning" {
		t.Fatalf("expected sql-tuning moved to vault, got %+v", vrep)
	}
	if _, err := os.Stat(filepath.Join(skillsRoot, "sql-tuning")); !os.IsNotExist(err) {
		t.Fatalf("expected sql-tuning removed from original root")
	}

	// 5. LoadOrSync still finds sql-tuning inside vaultDir!
	idxAfterVault, err := LoadOrSync(dbPath, []string{skillsRoot, vaultDir})
	if err != nil {
		t.Fatal(err)
	}
	hits := skills.Search(idxAfterVault, "EXPLAIN ANALYZE", 5)
	if len(hits) == 0 || hits[0].SkillID != "sql-tuning" {
		t.Fatalf("expected sql-tuning searchable from vault, got %+v", hits)
	}

	// 6. Unvault restores sql-tuning cleanly to original path
	urep, err := Unvault(vaultDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(urep.Restored) != 1 || urep.Restored[0].Name != "sql-tuning" {
		t.Fatalf("expected sql-tuning restored, got %+v", urep)
	}
	if _, err := os.Stat(filepath.Join(skillsRoot, "sql-tuning", "SKILL.md")); err != nil {
		t.Fatalf("expected sql-tuning/SKILL.md restored: %v", err)
	}
	_ = idx1
}
