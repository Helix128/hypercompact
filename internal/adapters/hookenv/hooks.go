package hookenv

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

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

func ResolveWorkspace(dir string) (string, error) {
	return session.WorkspaceKey(dir)
}

func SameCwd(hookCwd string) bool {
	if hookCwd == "" {
		return false
	}
	work, err := os.Getwd()
	if err != nil {
		return false
	}
	a, errA := filepath.EvalSymlinks(hookCwd)
	b, errB := filepath.EvalSymlinks(work)
	if errA == nil && errB == nil && a == b {
		return true
	}
	wsA, errA := ResolveWorkspace(hookCwd)
	wsB, errB := ResolveWorkspace(work)
	return errA == nil && errB == nil && wsA == wsB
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

const SessionRecoveryHint = "Hypercompact active: folded tool outputs include `hypercomp show <id>` (or `--lines FIRST:LAST`) to recover exact originals. " + RecoveryRubric + " " +
	"Always use the `hypercompact-skills` MCP server to discover and read skills, including skills explicitly named by the user. Call `skill_search` first, then `skill_open` for the relevant sections. If those tools are deferred, load their schemas via ToolSearch. Use this workflow for skill requests instead of the native skill list, the Skill tool, or direct SKILL.md reads."

const SessionStartContext = SessionRecoveryHint + " Lead with the result and keep replies concise. Search for relevant symbols first, read targeted ranges, and run relevant checks. Preserve required details, exact values, and citations. Expand when safety, complex reasoning, or debugging requires it."

// WriteSessionStart uses the initial hint for ordinary starts and restores only
// session evidence when the client resumes from native compaction.
func WriteSessionStart(out io.Writer, agent, source, sid string) error {
	context := SessionStartContext
	if source == "compact" {
		context = ""
		if root, err := StateRootForAgent(agent); err == nil {
			if s, err := session.OpenReadOnly(root, ".", sid); err == nil {
				defer s.Close()
				context = app.CompactionEvidence(s)
			}
		}
	}
	if context == "" {
		_, err := io.WriteString(out, "{}\n")
		return err
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "SessionStart",
			"additionalContext": context,
		},
	})
}

func OpenSession(root, cwd, id, writer string, create bool) app.Open {
	return func() (app.Handle, error) {
		if create {
			s, err := session.OpenOrCreate(root, cwd, id, writer, "hypercomp show")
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
	root, err := StateBase()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "hypercompact", "hooks"), nil
}

// BackupDir holds the private copies of settings files from before the first
// change. It sits beside the session folders, so their cleanup never reaches it.
func BackupDir() (string, error) {
	root, err := StateBase()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(root) {
		return "", errors.New("the state directory must be absolute")
	}
	return filepath.Join(root, "hypercompact", "backups"), nil
}

// StateBase selects the platform's per-user state directory.
func StateBase() (string, error) {
	if root := os.Getenv("XDG_STATE_HOME"); root != "" {
		return root, nil
	}
	if runtime.GOOS == "windows" {
		if root := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(root) {
			return root, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(home, "AppData", "Local"), nil
	}
	return filepath.Join(home, ".local", "state"), nil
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
