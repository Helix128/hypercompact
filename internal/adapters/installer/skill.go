package installer

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"hypercompact/skills"
)

// SkillPath returns the destination SKILL.md path for an agent and scope.
func SkillPath(agent, scope, projectDir string) (string, error) {
	if scope != "user" && scope != "project" {
		return "", fmt.Errorf("scope must be user or project")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch agent {
	case "claude":
		if scope == "project" {
			return filepath.Join(projectDir, ".claude", "skills", "hypercompact", "SKILL.md"), nil
		}
		if cfg := os.Getenv("CLAUDE_CONFIG_DIR"); cfg != "" {
			return filepath.Join(cfg, "skills", "hypercompact", "SKILL.md"), nil
		}
		return filepath.Join(home, ".claude", "skills", "hypercompact", "SKILL.md"), nil
	case "codex":
		if scope == "project" {
			return filepath.Join(projectDir, ".agents", "skills", "hypercompact", "SKILL.md"), nil
		}
		return filepath.Join(home, ".agents", "skills", "hypercompact", "SKILL.md"), nil
	case "agy":
		if scope == "project" {
			return filepath.Join(projectDir, ".agents", "skills", "hypercompact", "SKILL.md"), nil
		}
		return filepath.Join(home, ".gemini", "config", "skills", "hypercompact", "SKILL.md"), nil
	case "opencode":
		if scope == "project" {
			return filepath.Join(projectDir, ".opencode", "skills", "hypercompact", "SKILL.md"), nil
		}
		return filepath.Join(opencodeUserDir(home), "skills", "hypercompact", "SKILL.md"), nil
	default:
		return "", fmt.Errorf("unknown agent %q", agent)
	}
}

// InstallSkill writes the embedded Hypercompact SKILL.md for the given agent and
// scope. It returns no path when Claude Code's skills folder is closed to us.
func InstallSkill(agent, scope, projectDir string) (string, error) {
	path, err := SkillPath(agent, scope, projectDir)
	if err != nil {
		return "", err
	}
	if agent == "claude" && scope == "user" {
		if why, _ := closedSkills(); why != "" {
			if b, err := os.ReadFile(path); err == nil && bytes.Equal(b, skills.HypercompactSkillMD) {
				return path, nil
			}
			return "", nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".hc-skill-")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o644); err == nil {
		_, err = f.Write(skills.HypercompactSkillMD)
	}
	if err == nil {
		err = f.Close()
	} else {
		_ = f.Close()
	}
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

// UninstallSkill removes the Hypercompact SKILL.md (and its directory when empty).
func UninstallSkill(agent, scope, projectDir string) error {
	path, err := SkillPath(agent, scope, projectDir)
	if err != nil {
		return err
	}
	if agent == "claude" && scope == "user" {
		if _, linked := closedSkills(); linked {
			return nil
		}
		if _, err := hasPlugin(filepath.Dir(path)); err != nil {
			return err
		}
	}
	b, err := os.ReadFile(path)
	// A file where the folder would be holds no skill of ours.
	if noFile(err) || err == nil && !ourSkill(b) {
		return nil
	}
	if err != nil {
		return err
	}
	// Remove only the file we own; keep the directory if the user added files.
	if err := os.Remove(path); err != nil {
		return err
	}
	_ = os.Remove(filepath.Dir(path))
	return nil
}

// IsSkillInstalled reports whether the Hypercompact SKILL.md exists for the agent and scope.
func IsSkillInstalled(agent, scope, projectDir string) bool {
	path, err := SkillPath(agent, scope, projectDir)
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
