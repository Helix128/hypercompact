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

const SessionRecoveryHint = "Hypercompact active: folded tool outputs include `hc-hooks show <id>` (or `--lines FIRST:LAST`) to recover exact originals. " +
	"For skills, use the hypercompact-skills MCP tools (`skill_search`, then `skill_open`; load their schemas via ToolSearch if deferred) to list, find and read skills instead of loading full bodies with the Skill tool or answering from the native skill list."

const SessionStartContext = SessionRecoveryHint + " Lead with the result and keep replies concise. Search for relevant symbols first, read targeted ranges, and run relevant checks. Preserve required details, exact values, and citations. Expand when safety, complex reasoning, or debugging requires it."

func OpenSession(root, cwd, id, writer string, create bool) app.Open {
	return func() (app.Handle, error) {
		if create {
			return session.OpenOrCreate(root, cwd, id, writer, "hc-hooks show")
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
