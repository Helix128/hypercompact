package compact

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// MixedTestsV1 is the versioned kind for mixed pass/fail/skip test outputs.
const MixedTestsV1 = "codec/v1/mixed-tests"

func isSkipOrDiagnostic(line string) bool {
	if hasDiagnostic(line) {
		return true
	}
	low := strings.ToLower(line)
	for _, kw := range []string{"skip", "skipped", "ignored", "--- skip:", "○ "} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func isMixedPassingLine(line string) bool {
	if isSkipOrDiagnostic(line) {
		return false
	}
	return pytestLine.MatchString(line) ||
		cargoPassLine.MatchString(line) ||
		jsTestLine.MatchString(line)
}

func goMixedPassEnd(lines []string, start int) int {
	i := start
	for i+1 < len(lines) {
		mRun := goRunLine.FindStringSubmatch(lines[i])
		mPass := goPassLine.FindStringSubmatch(lines[i+1])
		if mRun == nil || mPass == nil || mRun[1] != mPass[1] ||
			isSkipOrDiagnostic(lines[i]) || isSkipOrDiagnostic(lines[i+1]) {
			break
		}
		i += 2
	}
	return i
}

// mixedTestsView collapses contiguous passing test runs (Go, Pytest, Cargo, JS)
// with exact 1-based line ranges while retaining every failure, skip, warning,
// duration, and summary line verbatim.
func mixedTestsView(original, id, recoverCmd, pointer string) (string, bool) {
	if !utf8.ValidString(original) {
		return "", false
	}
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	lines := strings.SplitAfter(original, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) < 5 {
		return "", false
	}

	var b strings.Builder
	changed := false
	for i := 0; i < len(lines); {
		if end := goMixedPassEnd(lines, i); end-i >= 8 {
			b.WriteString(lines[i])
			b.WriteString(lines[i+1])
			fmt.Fprintf(&b, "[passed: %d Go tests omitted, original lines %d:%d; recover: %s %s --lines %d:%d]\n",
				(end-i-4)/2, i+3, end-2, recoverCmd, id, i+3, end-2)
			b.WriteString(lines[end-2])
			b.WriteString(lines[end-1])
			changed = true
			i = end
			continue
		}
		if isMixedPassingLine(lines[i]) {
			j := i + 1
			for j < len(lines) && isMixedPassingLine(lines[j]) {
				j++
			}
			if j-i >= 4 {
				b.WriteString(lines[i])
				fmt.Fprintf(&b, "[passed: %d tests omitted, original lines %d:%d; recover: %s %s --lines %d:%d]\n",
					j-i-2, i+2, j-1, recoverCmd, id, i+2, j-1)
				b.WriteString(lines[j-1])
				changed = true
				i = j
				continue
			}
		}
		b.WriteString(lines[i])
		i++
	}
	if !changed {
		return "", false
	}
	out := strings.TrimSuffix(b.String(), "\n") + pointer
	if len(out) >= len(original) {
		return "", false
	}
	return out, true
}
