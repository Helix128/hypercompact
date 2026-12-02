package compact

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const defaultRecoverCmd = "hc-hooks show"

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
