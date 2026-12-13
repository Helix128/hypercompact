package compact

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	groupPy       = regexp.MustCompile(`^([^\s]+::[^\s]+) PASSED(?:\s+\[[ 0-9]+%\])?$`)
	groupPySum    = regexp.MustCompile(`^=+ ([0-9]+) passed in [0-9.]+s(?: \([0-9:.]+\))? =+$`)
	groupJS       = regexp.MustCompile(`^\s*✓ ([^\s]+) \([0-9]+(?:\.[0-9]+)?(?:ms|s)\)$`)
	groupFiles    = regexp.MustCompile(`^\s*Test Files\s+([0-9]+) passed \(([0-9]+)\)$`)
	groupTests    = regexp.MustCompile(`^\s*Tests\s+([0-9]+) passed \(([0-9]+)\)$`)
	groupNumber   = regexp.MustCompile(`^(.*?)([0-9]+)([^0-9]*)$`)
	groupPyBanner = regexp.MustCompile(`^(?:=+ test session starts =+|platform [^\r\n]+|rootdir: [^\r\n]+|configfile: [^\r\n]+|plugins: [^\r\n]+|collected [0-9]+ items?)$`)
)

// PassingSummary returns the literal totals for a complete successful suite.
func PassingSummary(original string) (string, bool) {
	_, _, tail, _, ok := parsePassingGroups(original)
	if !ok {
		return "", false
	}
	return strings.Join(tail, "\n"), true
}

func parsePassingGroups(original string) ([]string, []string, []string, string, bool) {
	if !strings.HasSuffix(original, "\n") || strings.Contains(original, "\r") {
		return nil, nil, nil, "", false
	}
	lines := strings.Split(strings.TrimSuffix(original, "\n"), "\n")
	var names []string
	var pre, tail []string
	kind := "pytest"
	i := 0
	for i < len(lines) && groupPyBanner.MatchString(lines[i]) {
		if hasDiagnostic(lines[i]) {
			return nil, nil, nil, "", false
		}
		pre = append(pre, lines[i])
		i++
	}
	for i < len(lines) && lines[i] == "" && len(pre) > 0 {
		pre = append(pre, lines[i])
		i++
	}
	for i < len(lines) {
		m := groupPy.FindStringSubmatch(lines[i])
		if m == nil {
			break
		}
		names = append(names, m[1])
		i++
	}
	if len(names) == 0 && len(pre) == 0 {
		kind = "Vitest"
		for i < len(lines) {
			m := groupJS.FindStringSubmatch(lines[i])
			if m == nil {
				break
			}
			names = append(names, m[1])
			i++
		}
	}
	if len(names) == 0 {
		return nil, nil, nil, "", false
	}
	for i < len(lines) && lines[i] == "" {
		i++
	}
	for _, line := range pre {
		if strings.HasPrefix(line, "collected ") {
			fields := strings.Fields(line)
			if !countEquals(fields[1], len(names)) {
				return nil, nil, nil, "", false
			}
		}
	}
	if kind == "pytest" {
		if i != len(lines)-1 {
			return nil, nil, nil, "", false
		}
		m := groupPySum.FindStringSubmatch(lines[i])
		if m == nil || !countEquals(m[1], len(names)) {
			return nil, nil, nil, "", false
		}
		tail = lines[i:]
	} else {
		if i+2 != len(lines) {
			return nil, nil, nil, "", false
		}
		f, t := groupFiles.FindStringSubmatch(lines[i]), groupTests.FindStringSubmatch(lines[i+1])
		if f == nil || t == nil || !countEquals(f[1], len(names)) || f[1] != f[2] || t[1] != t[2] || t[1] == "0" {
			return nil, nil, nil, "", false
		}
		tail = lines[i:]
	}
	return names, pre, tail, kind, true
}

// PassingGroups projects a complete, successful suite while retaining a recovery reference.
func PassingGroups(original, id, recoverCmd string) (string, bool) {
	names, pre, tail, kind, ok := parsePassingGroups(original)
	if !ok {
		return "", false
	}
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	var b strings.Builder
	for _, line := range pre {
		b.WriteString(line + "\n")
	}
	fmt.Fprintf(&b, "[hypercompact: %d %s passing identifiers; recover: %s %s]\n", len(names), kind, recoverCmd, id)
	// Consecutive identifiers share their longest prefix; ranges retain fixed width.
	for start := 0; start < len(names); {
		end := start + 1
		for end < len(names) && commonPrefix(names[start], names[end]) >= 4 {
			end++
		}
		prefix := names[start]
		for j := start + 1; j < end; j++ {
			prefix = prefix[:commonPrefix(prefix, names[j])]
		}
		if end-start == 1 {
			prefix = ""
		}
		fmt.Fprintf(&b, "prefix %q:\n", prefix)
		for j := start; j < end; {
			suffix := names[j][len(prefix):]
			m := groupNumber.FindStringSubmatch(suffix)
			k := j + 1
			if m != nil {
				n, err := strconv.Atoi(m[2])
				if err == nil {
					for k < end {
						next := groupNumber.FindStringSubmatch(names[k][len(prefix):])
						if next == nil || next[1] != m[1] || next[3] != m[3] || len(next[2]) != len(m[2]) {
							break
						}
						v, e := strconv.Atoi(next[2])
						if e != nil || v-n != k-j {
							break
						}
						k++
					}
				}
			}
			if k-j >= 3 {
				last := groupNumber.FindStringSubmatch(names[k-1][len(prefix):])
				fmt.Fprintf(&b, "  %q + [%s..%s] + %q\n", m[1], m[2], last[2], m[3])
				j = k
			} else {
				fmt.Fprintf(&b, "  %q\n", suffix)
				j++
			}
		}
		start = end
	}
	for _, line := range tail {
		b.WriteString(line + "\n")
	}
	if b.Len() >= len(original) {
		return "", false
	}
	return b.String(), true
}

func countEquals(s string, n int) bool { v, err := strconv.Atoi(s); return err == nil && v == n }
func commonPrefix(a, b string) int {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	return i
}
