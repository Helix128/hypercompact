package compact

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const defaultRecoverCmd = "hypercomp show"

// SliceLines returns 1-based inclusive FIRST:LAST lines from text.
func SliceLines(text, spec string) (string, error) {
	left, right, ok := strings.Cut(spec, ":")
	a, ea := strconv.Atoi(left)
	b, eb := strconv.Atoi(right)
	lines := strings.SplitAfter(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if !ok || ea != nil || eb != nil || a < 1 || b < a || b > len(lines) {
		return "", errors.New("invalid line range")
	}
	return strings.Join(lines[a-1:b], ""), nil
}

// Cargo emits this literal while waiting for another build's lock.
const cargoProgress = "    Blocking waiting for file lock on build directory\n"

func fold(original, id string) string {
	return foldWithRecover(original, id, defaultRecoverCmd)
}

func foldWithRecover(original, id, recoverCmd string) string {
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	lines := strings.SplitAfter(original, "\n")
	var b strings.Builder
	for i := 0; i < len(lines); {
		if end, names := passingSuite(lines, i); end > i {
			b.WriteString(lines[i])
			fmt.Fprintf(&b, "[hypercompact: all %d tests below passed, original lines %d-%d; recover: %s %s]\n", len(names), i+2, end, recoverCmd, id)
			for _, name := range names {
				b.WriteString(name)
				b.WriteByte('\n')
			}
			i = end
			continue
		}
		if end, names := passingGoTests(lines, i); end > i {
			fmt.Fprintf(&b, "[hypercompact: all %d Go tests below passed, original lines %d-%d; recover: %s %s]\n", len(names), i+1, end, recoverCmd, id)
			for _, name := range names {
				b.WriteString(name)
				b.WriteByte('\n')
			}
			i = end
			continue
		}
		if end, names := passingPytest(lines, i); end > i {
			fmt.Fprintf(&b, "[hypercompact: all %d pytest cases below passed, original lines %d-%d; recover: %s %s]\n", len(names), i+1, end, recoverCmd, id)
			for _, name := range names {
				b.WriteString(name)
				b.WriteByte('\n')
			}
			i = end
			continue
		}
		if end, names := passingJSTests(lines, i); end > i {
			fmt.Fprintf(&b, "[hypercompact: all %d JS/TS tests below passed, original lines %d-%d; recover: %s %s]\n", len(names), i+1, end, recoverCmd, id)
			for _, name := range names {
				b.WriteString(name)
				b.WriteByte('\n')
			}
			i = end
			continue
		}
		if end := benignBuildProgress(lines, i); end-i >= 8 {
			b.WriteString(lines[i])
			b.WriteString(lines[i+1])
			fmt.Fprintf(&b, "[hypercompact: omitted %d build/progress lines, original lines %d-%d; recover: %s %s]\n", end-i-4, i+3, end-2, recoverCmd, id)
			b.WriteString(lines[end-2])
			b.WriteString(lines[end-1])
			i = end
			continue
		}
		j := i + 1
		if lines[i] == cargoProgress {
			for j < len(lines) && lines[j] == cargoProgress {
				j++
			}
		}
		if j-i >= 4 {
			b.WriteString(lines[i])
			fmt.Fprintf(&b, "[hypercompact: omitted %d repeated progress lines, original lines %d-%d; recover: %s %s]\n", j-i-2, i+2, j-1, recoverCmd, id)
			b.WriteString(lines[j-1])
		} else {
			for k := i; k < j; k++ {
				b.WriteString(lines[k])
			}
		}
		i = j
	}
	return b.String()
}

// PersistentKind marks successful commands whose effect stays on disk
// (dependency installs, builds, git add/commit). Callers choose it only for
// exit 0; failures keep their normal families.
const PersistentKind = "persistent"

// FoldPersistent reduces a successful persistent-effect command to one status
// line plus a recovery pointer, keeping every diagnostic or exit-status line and
// the final summary line. It falls back to the regular fold when that is not
// clearly smaller or drops protected evidence (VerifyProtectedInvariants), so
// the result is always a deterministic function of its inputs.
func FoldPersistent(original, id, recoverCmd string) string {
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	lines := strings.SplitAfter(original, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	last := len(lines) - 1
	for last > 0 && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	var kept strings.Builder
	for i, line := range lines {
		if i == last || hasDiagnostic(line) || invExitCode.MatchString(line) {
			kept.WriteString(line)
			if !strings.HasSuffix(line, "\n") {
				kept.WriteByte('\n')
			}
		}
	}
	view := fmt.Sprintf("[hypercompact: %d output lines folded, effect persists on disk; recover: %s %s]\n", len(lines), recoverCmd, id) + kept.String()
	if !compactEnough(original, view) || !VerifyProtectedInvariants(original, view).Passed {
		return foldWithRecover(original, id, recoverCmd)
	}
	return view
}

// PersistentApplies reports whether FoldPersistent yields its status-line view
// rather than the generic fallback, so callers can keep the output's own kind
// (and its specialized fold) when the persistent view would not apply.
func PersistentApplies(original string) bool {
	const probe = "000000000000"
	return FoldPersistent(original, probe, defaultRecoverCmd) != foldWithRecover(original, probe, defaultRecoverCmd)
}

// ExitNote returns the marker line for a known non-zero exit code; callers omit it for 0. Codes of 128
// and above mean the process was killed by a signal, so the output may be partial.
func ExitNote(code int) string {
	if code >= 128 {
		return fmt.Sprintf("[hypercompact: exit=%d; terminated by signal; output may be partial]\n", code)
	}
	return fmt.Sprintf("[hypercompact: exit=%d]\n", code)
}
