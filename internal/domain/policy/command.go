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

// splitShellSegments splits cmd at its separators. piped[i] reports that
// segs[i] reads from a pipe, and opaque that cmd has unquoted syntax this parser
// does not follow: a subshell, group, substitution or input redirection.
func splitShellSegments(cmd string) (segs []string, piped []bool, opaque bool) {
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false
	fromPipe := false
	cut := func(nextFromPipe bool) {
		segs = append(segs, cur.String())
		piped = append(piped, fromPipe)
		cur.Reset()
		fromPipe = nextFromPipe
	}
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
		var prev, next byte
		if i > 0 {
			prev = cmd[i-1]
		}
		if i+1 < len(cmd) {
			next = cmd[i+1]
		}
		// Substitutions still run inside double quotes.
		if !inSingle && (c == '`' || c == '$' && next == '(') {
			opaque = true
		}
		if !inSingle && !inDouble {
			if c == '(' || c == '<' || c == '{' && next == ' ' {
				opaque = true
			}
			switch {
			case c == ';':
				cut(false)
				continue
			case c == '|' && next == '|':
				cut(false)
				i++
				continue
			case c == '|':
				cut(prev != '>') // >| overwrites a file
				if next == '&' {
					i++
				}
				continue
			case c == '&' && next == '&':
				cut(false)
				i++
				continue
			case c == '&' && next != '>' && prev != '>' && prev != '<':
				cut(false)
				continue
			}
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		cut(false)
	}
	return segs, piped, opaque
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
	// readerWord finds a filter name used as a word of its own.
	readerWord = regexp.MustCompile("(?:^|[\\s;|&(){}<>\"'`/])(?:cat|head|tail|sed|nl)(?:$|[\\s;|&(){}<>\"'`])")

	countFlag  = regexp.MustCompile(`^(?:-[qvz]|--(?:quiet|silent|verbose)|-[0-9]+|-[nc][+-]?[0-9]+[kKM]?|--(?:lines|bytes)=[+-]?[0-9]+[kKM]?)$`)
	countValue = regexp.MustCompile(`^[+-]?[0-9]+[kKM]?$`)
	sedFlag    = regexp.MustCompile(`^(?:-[nErsuz]+|--(?:quiet|silent|regexp-extended))$`)
	// sedExpressionFlag takes the next argument as a script, as -e and -ne do.
	sedExpressionFlag = regexp.MustCompile(`^-[nErsuz]*e$`)
	sedScript         = func() *regexp.Regexp {
		// Only printing, deleting and substituting: r, R, w and e reach files or run commands.
		const addr = `(?:[0-9]+|\$|/(?:\\.|[^/\\])*/)`
		var subst []string
		for _, d := range []string{"/", "|", "#", ",", "@"} {
			q := regexp.QuoteMeta(d)
			part := `(?:\\.|[^\\` + q + `])*`
			subst = append(subst, "s"+q+part+q+part+q+`[gpiI0-9]*`)
		}
		one := ` *(?:` + addr + `(?:,\+?` + addr + `)?!? *)?(?:[pdq=]|` + strings.Join(subst, "|") + `) *`
		return regexp.MustCompile(`^` + one + `(?:;` + one + `)*;?$`)
	}()
)

// isPipeFilter reports whether a cat, head, tail, sed or nl invocation reads
// only its standard input. Any argument it does not recognize counts as a file.
func isPipeFilter(bin string, args []string) bool {
	hasScript, needScript := false, bin == "sed"
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "2>&1" || a == "2>/dev/null" {
			continue
		}
		switch bin {
		case "cat":
			if !strings.HasPrefix(a, "-") || strings.ContainsAny(a, "<>") {
				return false
			}
		case "head", "tail":
			switch {
			case a == "-" || countFlag.MatchString(a):
			case (a == "-n" || a == "-c" || a == "--lines" || a == "--bytes") && i+1 < len(args) && countValue.MatchString(args[i+1]):
				i++
			default:
				return false
			}
		case "nl":
			switch {
			case len(a) == 2 && a[0] == '-' && strings.IndexByte("bdfhilnsvw", a[1]) >= 0:
				i++
			case !strings.HasPrefix(a, "-"):
				return false
			}
		case "sed":
			switch {
			case sedFlag.MatchString(a):
				continue
			case sedExpressionFlag.MatchString(a) && i+1 < len(args):
				i++
				a = args[i]
			case strings.HasPrefix(a, "--expression="):
				a = strings.TrimPrefix(a, "--expression=")
			case a == "-":
				continue
			case hasScript || strings.HasPrefix(a, "-"):
				return false
			}
			if !sedScript.MatchString(a) {
				return false
			}
			hasScript = true
		}
	}
	return !needScript || hasScript
}

// runsArguments reports whether a segment can run a command named in its arguments.
func runsArguments(bin string, fields []string) bool {
	switch bin {
	case "xargs", "parallel", "env", "time", "timeout", "nice", "nohup", "command", "builtin", "stdbuf",
		"sh", "bash", "zsh", "dash", "then", "do", "else", "elif", "if", "while", "until", "!":
		return true
	case "find":
		return slices.ContainsFunc(fields, func(f string) bool {
			return f == "-exec" || f == "-execdir" || f == "-ok" || f == "-okdir"
		})
	}
	return false
}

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

	segs, piped, opaque := splitShellSegments(trimmed)
	if opaque && readerWord.MatchString(trimmed) {
		return false
	}
	hasRealCmd := false
	for n, seg := range segs {
		fields := shellWords(seg)
		idx := 0
		for idx < len(fields) && isEnvAssign(fields[idx]) {
			idx++
		}
		if idx >= len(fields) {
			continue
		}
		bin := strings.ReplaceAll(baseCmdName(fields[idx]), `\`, "") // \cat skips an alias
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
		if runsArguments(bin, fields[idx:]) && readerWord.MatchString(strings.Join(fields[idx+1:], " ")) {
			return false
		}
		switch bin {
		case "vi", "vim", "nvim", "nano", "emacs", "less", "more", "top", "htop", "watch",
			"tmux", "screen", "ssh", "scp", "sftp", "ftp", "telnet", "sudo", "su", "passwd",
			"man", "fzf", "read", "clear", "reset", "exec", "eval", "exit", "logout", "source", ".",
			"diff", "colordiff", "delta", "bat", "xxd", "hexdump", "base64":
			return false
		case "cat", "head", "tail", "sed", "nl":
			// Allowed only as a filter: reading a pipe and naming no file.
			if !piped[n] || !isPipeFilter(bin, fields[idx+1:]) {
				return false
			}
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
// CanCompactBashCommand rejects (diffs, file readers, raw test output).
func PersistentEffect(cmd string) bool {
	if !CanCompactBashCommand(cmd) || strings.ContainsAny(cmd, "<>`$") {
		return false
	}
	segs, _, _ := splitShellSegments(strings.TrimSpace(cmd))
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
	return strings.Join(shellWords(tail), " ")
}

// shellWords splits s at unquoted spaces and removes the quotes.
func shellWords(s string) []string {
	var words []string
	var word strings.Builder
	inSingle, inDouble, started := false, false, false
	flush := func() {
		if started {
			words = append(words, word.String())
		}
		word.Reset()
		started = false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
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
		case c == ' ' || c == '\t':
			flush()
		default:
			word.WriteByte(c)
			started = true
		}
	}
	flush()
	return words
}
