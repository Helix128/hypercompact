package compact

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var dependencyLine = regexp.MustCompile(`^( {0,12}(?:Downloading|Downloaded|Compiling)) ([a-zA-Z0-9_][a-zA-Z0-9_-]*) (v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)\n$`)

// dependencyVersionRuns factors a repeated phase and version out of adjacent
// package records. Package names remain ordered, including duplicate names.
func dependencyVersionRuns(original, pointer string) string {
	if !utf8.ValidString(original) {
		return original
	}
	lines := strings.SplitAfter(original, "\n")
	var output strings.Builder
	changed := false
	for start := 0; start < len(lines); {
		fields := dependencyLine.FindStringSubmatch(lines[start])
		if fields == nil {
			output.WriteString(lines[start])
			start++
			continue
		}
		end := start + 1
		names := []string{fields[2]}
		for end < len(lines) {
			next := dependencyLine.FindStringSubmatch(lines[end])
			if next == nil || next[1] != fields[1] || next[3] != fields[3] {
				break
			}
			names = append(names, next[2])
			end++
		}
		if len(names) >= 4 {
			fmt.Fprintf(&output, "%s %s (packages, original lines %d:%d):\n", fields[1], fields[3], start+1, end)
			for _, name := range names {
				output.WriteString(name)
				output.WriteByte('\n')
			}
			changed = true
		} else {
			for _, line := range lines[start:end] {
				output.WriteString(line)
			}
		}
		start = end
	}
	if !changed {
		return original
	}
	return output.String() + pointer
}
