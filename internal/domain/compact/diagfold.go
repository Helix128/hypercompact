package compact

import (
	"fmt"
	"regexp"
	"strings"
)

// Block-aware fold for multi-line compiler diagnostics (gcc/clang, tsc,
// rustc) and panic/stack dumps. Header lines, file:line locations, notes that
// carry a diagnostic word, the first stackFramesKept frames of each stack and
// the counts survive; source snippets, carets, repeated context lines and
// deeper frames are dropped. Everything stays recoverable byte-exact through
// the bare pointer in the trailing summary line.

const stackFramesKept = 3

var (
	diagHeadRe  = regexp.MustCompile(`^(?:\S+:\d+(?::\d+)?: (?:fatal error|error|warning|note)\b|\S+\(\d+,\d+\): (?:error|warning)\b|(?:error|warning)(?:\[[A-Za-z0-9]+\])?: )`)
	diagGutter  = regexp.MustCompile(`^\s*(?:\d+\s*)?\|`)
	diagCaret   = regexp.MustCompile(`^\s*[~^ ]*\^[~^ ]*$`)
	rustLocRe   = regexp.MustCompile(`^\s*--> `)
	goroutineRe = regexp.MustCompile(`^goroutine \d+ \[.*\]:$`)
	rustFrameRe = regexp.MustCompile(`^\s+\d+: `)
	rustAtRe    = regexp.MustCompile(`^\s+at `)
)

func foldDiagBlocks(original, id, recoverCmd string) string {
	lines := strings.SplitAfter(original, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	var b strings.Builder
	var errs, warns, dropped, frames int
	seen := map[string]bool{}
	inBlock, inStack := false, false
	nFrames := 0
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		t := strings.TrimRight(l, "\r\n")
		switch {
		case strings.TrimSpace(t) == "":
			inBlock, inStack = false, false
		case diagHeadRe.MatchString(t):
			inBlock, inStack = true, false
			if strings.Contains(t, "warning") {
				warns++
			} else if !strings.Contains(t, "note") {
				errs++
			}
		case goroutineRe.MatchString(t) || strings.HasPrefix(t, "stack backtrace:"):
			inBlock, inStack, nFrames = false, true, 0
		case inStack:
			n := 0 // lines in this frame
			switch {
			case rustFrameRe.MatchString(t):
				n = 1
				if i+1 < len(lines) && rustAtRe.MatchString(lines[i+1]) {
					n = 2
				}
			case !strings.HasPrefix(t, "\t") && !strings.HasPrefix(t, " ") && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\t"):
				n = 2
			}
			if n == 0 {
				inStack = false
				break
			}
			nFrames++
			if nFrames > stackFramesKept && !strings.HasPrefix(t, "created by") && !hasDiagnostic(t) {
				dropped += n
				frames++
				i += n - 1
				continue
			}
			for k := 0; k < n; k++ {
				b.WriteString(lines[i+k])
			}
			i += n - 1
			continue
		case inBlock:
			drop := false
			switch {
			case hasDiagnostic(t) || rustLocRe.MatchString(t):
			case diagGutter.MatchString(t) || diagCaret.MatchString(t):
				drop = true
			default:
				key := strings.TrimSpace(t)
				drop = seen[key]
				seen[key] = true
			}
			if drop {
				dropped++
				continue
			}
		}
		b.WriteString(l)
	}
	if dropped == 0 {
		return original
	}
	if !strings.HasSuffix(b.String(), "\n") {
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "[hypercompact: %d errors, %d warnings, %d stack frames; omitted %d snippet/caret/repeated/frame lines; recover: %s %s]\n", errs, warns, frames, dropped, recoverCmd, id)
	return b.String()
}
