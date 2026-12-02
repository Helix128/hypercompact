// Package hooks implements Hypercompact's official lifecycle hook handlers,
// wrapper executor, and non-destructive installer for Claude Code, Codex CLI,
// and Antigravity (agy).
package hooks

import (
	"regexp"
	"strings"
)

var eligibleCommand = regexp.MustCompile(`^(?:/[A-Za-z0-9_./-]+/)?(?:` +
	`cargo (?:build|check|test|clippy)|` +
	`go (?:test|build|vet)|` +
	`pytest|python3 -m pytest|` +
	`(?:npm|pnpm) (?:test|ci|install|run test|run build)|` +
	`(?:npx )?(?:vitest|jest|tsc|eslint)|` +
	`docker build|` +
	`git (?:log|status)` +
	`)(?: [A-Za-z0-9_.,=@/:-]+)*(?: 2>&1)?$`)

// ParseEligibleCommand parses a strict, single-command invocation eligible for hc-hooks exec.
func ParseEligibleCommand(cmd string) (argv []string, mergeStderr bool, ok bool) {
	if !eligibleCommand.MatchString(cmd) {
		return nil, false, false
	}
	fields := strings.Fields(cmd)
	if len(fields) < 2 {
		return nil, false, false
	}
	if fields[len(fields)-1] == "2>&1" {
		mergeStderr = true
		fields = fields[:len(fields)-1]
	}
	if len(fields) < 2 {
		return nil, false, false
	}
	return fields, mergeStderr, true
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// BuildWrappedCommand builds a POSIX shell-safe command line invoking hc-hooks exec.
func BuildWrappedCommand(selfBin, agent, sessionID, callID, mode string, mergeStderr bool, argv []string) string {
	parts := []string{
		shellQuote(selfBin),
		"exec",
		"--agent", shellQuote(agent),
		"--session", shellQuote(sessionID),
		"--call-id", shellQuote(callID),
		"--mode", shellQuote(mode),
	}
	if mergeStderr {
		parts = append(parts, "--merge-stderr")
	}
	parts = append(parts, "--")
	for _, a := range argv {
		parts = append(parts, shellQuote(a))
	}
	return strings.Join(parts, " ")
}
