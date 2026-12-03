package skillsfs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// VaultEntry records the original path of a vaulted skill directory for 1:1 restoration.
type VaultEntry struct {
	Name         string `json:"name"`
	OriginalPath string `json:"original_path"`
	VaultPath    string `json:"vault_path"`
}

// VaultManifest persists all moved skill directories inside the vault.
type VaultManifest struct {
	Entries []VaultEntry `json:"entries"`
}

// VaultReport summarizes a Vault or Unvault operation.
type VaultReport struct {
	VaultDir string       `json:"vault_dir"`
	Moved    []VaultEntry `json:"moved,omitempty"`
	Skipped  []string     `json:"skipped,omitempty"`
	Restored []VaultEntry `json:"restored,omitempty"`
	DryRun   bool         `json:"dry_run,omitempty"`
}

// Vault moves skill directories from roots into vaultDir (excluding keep and hypercompact),
// recording original paths in manifest.json so Unvault restores everything cleanly.
func Vault(vaultDir string, roots []string, keep []string, dryRun bool) (VaultReport, error) {
	if vaultDir == "" {
		vaultDir = DefaultVaultDir()
	}
	absVault, err := filepath.Abs(vaultDir)
	if err != nil {
		return VaultReport{}, err
	}
	if len(roots) == 0 {
		cwd, _ := os.Getwd()
		roots = DefaultSkillRoots(cwd)
	}

	keepSet := map[string]bool{"hypercompact": true}
	for _, k := range keep {
		k = strings.TrimSpace(strings.ToLower(k))
		if k != "" {
			keepSet[k] = true
		}
	}

	manifest, err := loadManifest(filepath.Join(absVault, "manifest.json"))
	if err != nil {
		return VaultReport{}, err
	}

	report := VaultReport{VaultDir: absVault, DryRun: dryRun}
	seenDirs := make(map[string]bool)

	for _, root := range roots {
		absRoot, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if absRoot == absVault || strings.HasPrefix(absRoot, absVault+string(filepath.Separator)) {
			continue
		}
		entries, err := os.ReadDir(absRoot)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			name := ent.Name()
			skillDir := filepath.Join(absRoot, name)
			if seenDirs[skillDir] {
				continue
			}
			seenDirs[skillDir] = true

			if _, err := os.Stat(filepath.Join(skillDir, "SKILL.md")); err != nil {
				continue
			}
			if keepSet[strings.ToLower(name)] {
				report.Skipped = append(report.Skipped, skillDir)
				continue
			}

			dest := filepath.Join(absVault, name)
			if _, err := os.Stat(dest); err == nil {
				dest = uniqueDestPath(absVault, name)
			}

			entry := VaultEntry{
				Name:         name,
				OriginalPath: skillDir,
				VaultPath:    dest,
			}
			if !dryRun {
				if err := os.MkdirAll(absVault, 0o755); err != nil {
					return report, err
				}
				if err := os.Rename(skillDir, dest); err != nil {
					return report, fmt.Errorf("move %s -> %s: %w", skillDir, dest, err)
				}
				manifest.Entries = append(manifest.Entries, entry)
			}
			report.Moved = append(report.Moved, entry)
		}
	}

	if !dryRun && len(report.Moved) > 0 {
		if err := saveManifestAtomic(filepath.Join(absVault, "manifest.json"), manifest); err != nil {
			return report, err
		}
	}
	return report, nil
}

// Unvault restores all vaulted skill directories back to their original paths.
func Unvault(vaultDir string) (VaultReport, error) {
	if vaultDir == "" {
		vaultDir = DefaultVaultDir()
	}
	absVault, err := filepath.Abs(vaultDir)
	if err != nil {
		return VaultReport{}, err
	}
	manifestPath := filepath.Join(absVault, "manifest.json")
	manifest, err := loadManifest(manifestPath)
	if err != nil {
		return VaultReport{}, err
	}

	report := VaultReport{VaultDir: absVault}
	var remaining []VaultEntry

	for _, entry := range manifest.Entries {
		if _, err := os.Stat(entry.VaultPath); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(entry.OriginalPath), 0o755); err != nil {
			remaining = append(remaining, entry)
			return report, err
		}
		if err := os.Rename(entry.VaultPath, entry.OriginalPath); err != nil {
			remaining = append(remaining, entry)
			return report, fmt.Errorf("restore %s -> %s: %w", entry.VaultPath, entry.OriginalPath, err)
		}
		report.Restored = append(report.Restored, entry)
	}

	manifest.Entries = remaining
	if err := saveManifestAtomic(manifestPath, manifest); err != nil {
		return report, err
	}
	return report, nil
}

func uniqueDestPath(vaultDir, name string) string {
	for i := 2; ; i++ {
		cand := filepath.Join(vaultDir, fmt.Sprintf("%s-%d", name, i))
		if _, err := os.Stat(cand); errors.Is(err, os.ErrNotExist) {
			return cand
		}
	}
}

func loadManifest(path string) (VaultManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return VaultManifest{}, nil
		}
		return VaultManifest{}, err
	}
	var m VaultManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return VaultManifest{}, err
	}
	return m, nil
}

func saveManifestAtomic(path string, m VaultManifest) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".manifest-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, path)
}
