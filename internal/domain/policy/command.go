// Package hooks implements Hypercompact's official lifecycle hook handlers,
// wrapper executor, and non-destructive installer for Claude Code, Codex CLI,
// Antigravity (agy) and OpenCode.
package policy

import (
	"regexp"
	"slices"
	"strings"
)

var eligibleCommand = regexp.MustCompile(`^(?:/[A-Za-z0-9_./-]+/)?(?:` +
	`cargo (?:build|check|test|clippy)|` +
	`go (?:test|build|vet)|` +
	`pytest|python3 -m pytest|` +
	`(?:npm|pnpm) (?:test|ci|install|run test|run build)|` +
	`(?:npx )?(?:vitest|jest|tsc|eslint)|` +
	`docker build|` +
	`git (?:log|status|grep)|` +
	`rg|grep|find|fd|gh` +
	`)(?: [A-Za-z0-9_.,=@/:-]+)*(?: 2>&1)?$`)

// ParseEligibleCommand parses a strict, single-command invocation eligible for hypercomp exec.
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

func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// ShellQuotePowerShell returns a literal PowerShell string.
func ShellQuotePowerShell(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func splitShellSegments(cmd string) []string {
	var segs []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' && !inSingle {
			cur.WriteByte(c)
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(c)
			continue
		}
		if !inSingle && !inDouble {
			if c == ';' || c == '|' {
				segs = append(segs, cur.String())
				cur.Reset()
				if c == '|' && i+1 < len(cmd) && cmd[i+1] == '|' {
					i++
				}
				continue
			}
			if c == '&' && i+1 < len(cmd) && cmd[i+1] == '&' {
				segs = append(segs, cur.String())
				cur.Reset()
				i++
				continue
			}
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		segs = append(segs, cur.String())
	}
	return segs
}

func isEnvAssign(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := tok[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func baseCmdName(tok string) string {
	tok = strings.Trim(tok, `"'`)
	if idx := strings.LastIndexByte(tok, '/'); idx >= 0 {
		tok = tok[idx+1:]
	}
	return tok
}

func isTestOrBuildCommand(bin, sub string, fields []string) bool {
	switch bin {
	case "cargo", "go", "npm", "pnpm", "yarn", "bun", "npx", "vitest", "jest", "mocha", "ava",
		"pytest", "py.test", "tsc", "eslint", "make", "cmake", "ninja", "gradle", "mvn", "ctest":
		return true
	case "python", "python3":
		for i := 1; i+1 < len(fields); i++ {
			if fields[i] == "-m" && (fields[i+1] == "pytest" || fields[i+1] == "unittest") {
				return true
			}
		}
	case "docker":
		return sub == "build" || sub == "compose"
	}
	return false
}

func hasRawOutputFlag(bin, sub string, fields []string) bool {
	if !isTestOrBuildCommand(bin, sub, fields) {
		return false
	}
	isPytest := bin == "pytest" || bin == "py.test" || (bin == "python" || bin == "python3")
	for _, raw := range fields[1:] {
		tok := strings.Trim(raw, `"'`)
		switch tok {
		case "--nocapture", "--show-output", "--verbose", "--capture=no":
			return true
		case "-s":
			if isPytest {
				return true
			}
		}
		if len(tok) >= 3 && tok[0] == '-' && strings.Trim(tok[1:], "v") == "" {
			return true
		}
	}
	return false
}

var (
	// trailingFilter is a final head or tail on a pipe with at most one count.
	// The first group is the character before the pipe, which rules out ||, \| and >|.
	trailingFilter = regexp.MustCompile(`(^|[^|\\>])\|&?[ \t]*(?:head|tail)(?:[ \t]+(?:-[0-9]+|-[nc][ \t]*\+?[0-9]+|--(?:lines|bytes)=\+?[0-9]+))?$`)
	// printsFiles names the programs that keep a filtered command whole.
	printsFiles = regexp.MustCompile(`\b(?:cat|head|tail|sed|nl|bat|xxd|hexdump|base64|diff|show)\b`)
)

// CanCompactBashCommand reports whether a shell command is safe to wrap or compact generically.
func CanCompactBashCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" || len(trimmed) > 4096 || strings.ContainsAny(trimmed, "\r\n") || strings.Contains(trimmed, "<<") {
		return false
	}
	if strings.HasSuffix(trimmed, "&") && !strings.HasSuffix(trimmed, "&&") && !strings.HasSuffix(trimmed, ">&") {
		return false
	}
	// The legacy hc-hooks and hc-proxy names stay in the guard so older installs are still skipped.
	if strings.Contains(trimmed, "hc-hooks") || strings.Contains(trimmed, "hypercomp") || strings.Contains(trimmed, "hc-proxy") {
		return false
	}

	rest := trimmed
	for m := trailingFilter.FindStringSubmatchIndex(rest); m != nil; m = trailingFilter.FindStringSubmatchIndex(rest) {
		rest = strings.TrimSpace(rest[:m[3]])
	}
	if rest != trimmed && printsFiles.MatchString(rest) {
		return false
	}

	hasRealCmd := false
	for _, seg := range splitShellSegments(rest) {
		fields := strings.Fields(seg)
		idx := 0
		for idx < len(fields) && isEnvAssign(fields[idx]) {
			idx++
		}
		if idx >= len(fields) {
			continue
		}
		bin := baseCmdName(fields[idx])
		sub := ""
		if idx+1 < len(fields) {
			sub = strings.Trim(fields[idx+1], `"'`)
		}
		if bin == "git" && (sub == "diff" || sub == "show" || sub == "format-patch" || sub == "apply" || sub == "patch") {
			return false
		}
		if hasRawOutputFlag(bin, sub, fields[idx:]) {
			return false
		}
		switch bin {
		case "vi", "vim", "nvim", "nano", "emacs", "less", "more", "top", "htop", "watch",
			"tmux", "screen", "ssh", "scp", "sftp", "ftp", "telnet", "sudo", "su", "passwd",
			"man", "fzf", "read", "clear", "reset", "exec", "eval", "exit", "logout", "source", ".",
			"diff", "colordiff", "delta", "cat", "head", "tail", "sed", "nl", "bat", "xxd", "hexdump", "base64":
			return false
		case "cd", "export", "unset", "alias", "pwd", "true", "false", ":":
			continue
		default:
			hasRealCmd = true
		}
	}
	return hasRealCmd
}

// ShouldWrapCommand returns either direct-exec argv or shell-wrapped command for PreToolUse hooks.
func ShouldWrapCommand(cmd string) (argv []string, mergeStderr bool, useShell bool, ok bool) {
	if !CanCompactBashCommand(cmd) {
		return nil, false, false, false
	}
	if argv, mergeStderr, ok = ParseEligibleCommand(cmd); ok {
		return argv, mergeStderr, false, true
	}
	return []string{cmd}, false, true, true
}

// BuildWrappedCommand builds a POSIX shell-safe command line invoking hypercomp exec.
func BuildWrappedCommand(selfBin, agent, sessionID, callID, mode string, mergeStderr, useShell bool, argv []string) string {
	return buildWrappedCommand(ShellQuote, "", selfBin, agent, sessionID, callID, mode, mergeStderr, useShell, argv)
}

// BuildPowerShellWrappedCommand builds a PowerShell invocation of hypercomp exec.
func BuildPowerShellWrappedCommand(selfBin, agent, sessionID, callID, mode string, mergeStderr, useShell bool, argv []string) string {
	return buildWrappedCommand(ShellQuotePowerShell, "& ", selfBin, agent, sessionID, callID, mode, mergeStderr, useShell, argv)
}

func buildWrappedCommand(quote func(string) string, prefix, selfBin, agent, sessionID, callID, mode string, mergeStderr, useShell bool, argv []string) string {
	parts := []string{
		prefix + quote(selfBin),
		"exec",
		"--agent", quote(agent),
		"--session", quote(sessionID),
		"--call-id", quote(callID),
		"--mode", quote(mode),
	}
	if mergeStderr {
		parts = append(parts, "--merge-stderr")
	}
	if useShell {
		parts = append(parts, "--shell")
	}
	parts = append(parts, "--")
	for _, a := range argv {
		parts = append(parts, quote(a))
	}
	return strings.Join(parts, " ")
}

// Agents lists every supported client in display order.
var Agents = []string{"claude", "codex", "agy", "opencode"}

func ValidAgent(a string) bool { return slices.Contains(Agents, a) }

func ValidMode(mode string) bool { return mode == "observe" || mode == "compact" }

// persistentSubcommands lists invocations whose effect stays on disk after a
// successful run, so their output can shrink to a status line plus a pointer.
// An empty entry means the bare tool name qualifies.
var persistentSubcommands = map[string][]string{
	"npm":    {"install", "i", "ci", "add", "run build"},
	"pnpm":   {"install", "i", "add", "run build", "build"},
	"yarn":   {"", "install", "add", "build", "run build"},
	"bun":    {"install", "i", "add", "run build"},
	"pip":    {"install"},
	"pip3":   {"install"},
	"uv":     {"sync", "add", "pip install"},
	"poetry": {"install", "add"},
	"bundle": {"install"},
	"cargo":  {"build", "fetch", "install"},
	"go":     {"build", "install", "get", "mod download", "mod tidy"},
	"make":   {"", "all", "build"},
	"docker": {"build"},
	"git":    {"add", "commit", "stash", "fetch", "pull", "push", "clone", "checkout", "switch"},
}

// PersistentEffect reports whether cmd is one simple invocation whose successful
// effect persists on disk (dependency install, build, git add/commit). Verbose,
// dry-run, piped or chained commands never qualify, nor does anything
// CanCompactBashCommand rejects (diffs, cat/sed, raw test output).
func PersistentEffect(cmd string) bool {
	if !CanCompactBashCommand(cmd) || strings.ContainsAny(cmd, "<>`$") {
		return false
	}
	segs := splitShellSegments(strings.TrimSpace(cmd))
	if len(segs) != 1 {
		return false
	}
	fields := strings.Fields(segs[0])
	for len(fields) > 0 && isEnvAssign(fields[0]) {
		fields = fields[1:]
	}
	if len(fields) == 0 {
		return false
	}
	bin := baseCmdName(fields[0])
	args := fields[1:]
	if (bin == "python" || bin == "python3") && len(args) >= 2 && args[0] == "-m" && args[1] == "pip" {
		bin, args = "pip", args[2:]
	}
	var words []string
	for _, a := range args {
		switch a {
		case "-v", "-vv", "-vvv", "--verbose", "--dry-run", "-n":
			return false
		}
		if !strings.HasPrefix(a, "-") {
			words = append(words, a)
		}
	}
	for _, sub := range persistentSubcommands[bin] {
		want := strings.Fields(sub)
		if len(want) == 0 {
			if len(words) == 0 {
				return true
			}
			continue
		}
		if len(words) >= len(want) && strings.Join(words[:len(want)], " ") == sub {
			return true
		}
	}
	return false
}

// UnwrapCommand returns the user's command from a BuildWrappedCommand line, or
// cmd unchanged when it is not an hypercomp exec wrapper.
func UnwrapCommand(cmd string) string {
	_, tail, ok := strings.Cut(cmd, " -- ")
	if !ok || !strings.Contains(cmd, " exec --agent ") {
		return cmd
	}
	var out, word strings.Builder
	inSingle, inDouble, started := false, false, false
	flush := func() {
		if started {
			if out.Len() > 0 {
				out.WriteByte(' ')
			}
			out.WriteString(word.String())
		}
		word.Reset()
		started = false
	}
	for i := 0; i < len(tail); i++ {
		c := tail[i]
		switch {
		case inSingle && c == '\'':
			inSingle = false
		case inDouble && c == '"':
			inDouble = false
		case inSingle || inDouble:
			word.WriteByte(c)
		case c == '\'':
			inSingle, started = true, true
		case c == '"':
			inDouble, started = true, true
		case c == ' ':
			flush()
		default:
			word.WriteByte(c)
			started = true
		}
	}
	flush()
	return out.String()
}
