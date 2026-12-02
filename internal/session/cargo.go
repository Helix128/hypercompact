package session

import (
	"regexp"
	"strconv"
	"strings"
)

var runningTests = regexp.MustCompile(`^running ([1-9][0-9]*) tests\n$`)
var testName = regexp.MustCompile(`^test ([[:alnum:]_:.-]+) \.\.\. ok\n$`)
var suiteResult = regexp.MustCompile(`^test result: ok\. ([0-9]+) passed; 0 failed; 0 ignored; 0 measured; [0-9]+ filtered out; finished in [0-9]+(?:\.[0-9]+)?s\n?$`)

// Only condense a self-contained, all-green libtest suite with exact counts.
// Retain every test name and its order, including names that look similar.
func passingSuite(lines []string, start int) (int, []string) {
	if !strings.HasPrefix(lines[start], "running ") {
		return 0, nil
	}
	head := runningTests.FindStringSubmatch(lines[start])
	if head == nil {
		return 0, nil
	}
	n, err := strconv.Atoi(head[1])
	if err != nil || n < 4 || n > len(lines)-start-2 {
		return 0, nil
	}
	end := start + 1 + n
	last := end
	if lines[last] == "\n" {
		last++
	}
	if last >= len(lines) {
		return 0, nil
	}
	summary := suiteResult.FindStringSubmatch(lines[last])
	if summary == nil || summary[1] != head[1] {
		return 0, nil
	}
	names := make([]string, 0, n)
	for _, line := range lines[start+1 : end] {
		m := testName.FindStringSubmatch(line)
		if m == nil {
			return 0, nil
		}
		names = append(names, m[1])
	}
	return end, names
}
