package skillsfs

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hypercompact/internal/domain/skills"
)

const maxExtraFileBytes = 512 * 1024

// SyncStats summarizes incremental index changes during a Sync pass.
type SyncStats struct {
	Total   int `json:"total"`
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Reused  int `json:"reused"`
	Removed int `json:"removed"`
}

// DefaultDBPath returns the local skill-tree index file path.
func DefaultDBPath() string {
	if env := strings.TrimSpace(os.Getenv("HYPERCOMP_SKILLS_DB")); env != "" {
		return env
	}
	if cacheDir, err := os.UserCacheDir(); err == nil && cacheDir != "" {
		return filepath.Join(cacheDir, "hypercompact", "skills-index.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "hypercompact", "skills-index.json")
}

// DefaultVaultDir returns the reversible skill vault directory.
func DefaultVaultDir() string {
	if env := strings.TrimSpace(os.Getenv("HYPERCOMP_SKILLS_VAULT")); env != "" {
		return env
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".hypercompact", "skills-vault")
}

// DefaultSkillRoots returns existing skill directories across project-local, user-global, and vault scopes.
func DefaultSkillRoots(cwd string) []string {
	var candidates []string
	if cwd != "" {
		candidates = append(candidates,
			filepath.Join(cwd, ".claude", "skills"),
			filepath.Join(cwd, ".agents", "skills"),
			filepath.Join(cwd, ".gemini", "skills"),
			filepath.Join(cwd, "skills"),
		)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".claude", "skills"),
			filepath.Join(home, ".agents", "skills"),
			filepath.Join(home, ".gemini", "skills"),
			filepath.Join(home, ".gemini", "config", "skills"),
		)
	}
	candidates = append(candidates, DefaultVaultDir())

	seen := make(map[string]bool)
	var roots []string
	for _, dir := range candidates {
		abs, err := filepath.Abs(dir)
		if err != nil || seen[abs] {
			continue
		}
		seen[abs] = true
		if info, err := os.Stat(abs); err == nil && info.IsDir() {
			roots = append(roots, abs)
		}
	}
	return roots
}

// LoadOrSync refreshes the index incrementally from roots and returns the up-to-date Index.
func LoadOrSync(dbPath string, roots []string) (skills.Index, error) {
	idx, _, err := Sync(dbPath, roots)
	return idx, err
}

// Sync scans roots for SKILL.md bundles, reuses unchanged SkillDoc entries by ContentHash, and writes dbPath atomically.
func Sync(dbPath string, roots []string) (skills.Index, SyncStats, error) {
	if dbPath == "" {
		dbPath = DefaultDBPath()
	}
	if len(roots) == 0 {
		cwd, _ := os.Getwd()
		roots = DefaultSkillRoots(cwd)
	}

	prev, _ := loadIndex(dbPath)
	prevBySource := make(map[string]skills.SkillDoc, len(prev.Skills))
	for _, doc := range prev.Skills {
		prevBySource[doc.SourcePath] = doc
	}

	var stats SyncStats
	var docs []skills.SkillDoc
	seenIDs := make(map[string]bool)
	seenSources := make(map[string]bool)

	for _, root := range roots {
		absRoot, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		info, err := os.Stat(absRoot)
		if err != nil || !info.IsDir() {
			continue
		}

		var skillFiles []string
		_ = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				base := d.Name()
				if base == ".git" || base == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Name() == "SKILL.md" {
				skillFiles = append(skillFiles, path)
			}
			return nil
		})
		sort.Strings(skillFiles)

		for _, skillPath := range skillFiles {
			if seenSources[skillPath] {
				continue
			}
			seenSources[skillPath] = true

			rawBytes, err := os.ReadFile(skillPath)
			if err != nil {
				continue
			}
			raw := string(rawBytes)
			skillDir := filepath.Dir(skillPath)
			extras := readExtraFiles(skillDir)
			norm := strings.ReplaceAll(raw, "\r\n", "\n")
			hash := skills.ComputeContentHash(norm, extras)

			dirID := filepath.Base(skillDir)
			var doc skills.SkillDoc
			if old, ok := prevBySource[skillPath]; ok && old.ContentHash == hash {
				doc = old
				if seenIDs[doc.ID] {
					continue
				}
				stats.Reused++
			} else {
				doc = skills.ParseSkillMarkdown(dirID, skillPath, absRoot, raw, extras)
				if seenIDs[doc.ID] {
					continue
				}
				if ok {
					stats.Updated++
				} else {
					stats.Added++
				}
			}

			seenIDs[doc.ID] = true
			docs = append(docs, doc)
		}
	}

	for _, old := range prev.Skills {
		if !seenIDs[old.ID] {
			stats.Removed++
		}
	}
	stats.Total = len(docs)

	idx := skills.Index{
		Version:   1,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Skills:    docs,
	}
	if err := saveIndexAtomic(dbPath, idx); err != nil {
		return idx, stats, err
	}
	return idx, stats, nil
}

func readExtraFiles(skillDir string) []skills.ExtraFile {
	var extras []skills.ExtraFile
	for _, sub := range []struct {
		dir  string
		kind string
	}{
		{dir: "references", kind: "reference"},
		{dir: "scripts", kind: "script"},
	} {
		subPath := filepath.Join(skillDir, sub.dir)
		info, err := os.Stat(subPath)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(subPath, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			fi, err := d.Info()
			if err != nil || fi.Size() > maxExtraFileBytes {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil || isBinary(data) {
				return nil
			}
			rel, err := filepath.Rel(skillDir, path)
			if err != nil {
				return nil
			}
			extras = append(extras, skills.ExtraFile{
				RelPath: filepath.ToSlash(rel),
				Kind:    sub.kind,
				Content: string(data),
			})
			return nil
		})
	}
	return extras
}

func isBinary(data []byte) bool {
	limit := len(data)
	if limit > 512 {
		limit = 512
	}
	for i := 0; i < limit; i++ {
		if data[i] == 0 {
			return true
		}
	}
	return false
}

func loadIndex(path string) (skills.Index, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return skills.Index{Version: 1}, nil
		}
		return skills.Index{}, err
	}
	var idx skills.Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return skills.Index{Version: 1}, nil
	}
	return idx, nil
}

func saveIndexAtomic(path string, idx skills.Index) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".skills-index-*.tmp")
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
