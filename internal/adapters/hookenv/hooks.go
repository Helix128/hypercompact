package hookenv

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"hypercompact/internal/adapters/protocol/strictjson"
	session "hypercompact/internal/adapters/storage/fs"
	app "hypercompact/internal/application/hooks"
	"hypercompact/internal/domain/policy"
)

func ReadBounded(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, strictjson.MaxBytes+1))
	if len(b) > strictjson.MaxBytes {
		return nil, io.ErrShortBuffer
	}
	return b, err
}

func SameCwd(hookCwd string) bool {
	if hookCwd == "" {
		return false
	}
	work, err := os.Getwd()
	if err != nil {
		return false
	}
	a, err := filepath.EvalSymlinks(hookCwd)
	if err != nil {
		return false
	}
	b, err := filepath.EvalSymlinks(work)
	return err == nil && a == b
}

func CanonAbsDir(dir string) (string, bool) {
	if !filepath.IsAbs(dir) {
		return "", false
	}
	c, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return filepath.Clean(dir), true
	}
	return c, true
}

// RecoveryRubric says when to recover, not just how (the MCP artifact_evidence description repeats it).
const RecoveryRubric = "If your answer depends on lines you cannot see, recover that range first; do not infer them or re-run the command."

const SessionRecoveryHint = "Hypercompact active: folded tool outputs include `hc-hooks show <id>` (or `--lines FIRST:LAST`) to recover exact originals. " + RecoveryRubric + " " +
	"Always use the `hypercompact-skills` MCP server to discover and read skills, including skills explicitly named by the user. Call `skill_search` first, then `skill_open` for the relevant sections. If those tools are deferred, load their schemas via ToolSearch. Use this workflow for skill requests instead of the native skill list, the Skill tool, or direct SKILL.md reads."

const SessionStartContext = SessionRecoveryHint + " Lead with the result and keep replies concise. Search for relevant symbols first, read targeted ranges, and run relevant checks. Preserve required details, exact values, and citations. Expand when safety, complex reasoning, or debugging requires it."

func OpenSession(root, cwd, id, writer string, create bool) app.Open {
	return func() (app.Handle, error) {
		if create {
			s, err := session.OpenOrCreate(root, cwd, id, writer, "hc-hooks show")
			if err != nil {
				return nil, err
			}
			s.UseShortRefs()
			return s, nil
		}
		return session.Open(root, cwd, id, writer)
	}
}

func StateRoot() (string, error) {
	if root := os.Getenv("HC_HOOKS_STATE_DIR"); root != "" {
		if !filepath.IsAbs(root) {
			return "", errors.New("HC_HOOKS_STATE_DIR must be absolute")
		}
		return root, nil
	}
	root := os.Getenv("XDG_STATE_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(root, "hypercompact", "hooks"), nil
}

func StateRootForAgent(agent string) (string, error) {
	if !policy.ValidAgent(agent) {
		return "", fmt.Errorf("unknown agent %q", agent)
	}
	root, err := StateRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, agent), nil
}
