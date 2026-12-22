package compact

import (
	"regexp"
	"slices"
	"strings"
)

// A failure message often carries no diagnostic word, so the lines of a failed
// test are found through the runner's own markers. Output without a failure
// marker is not affected.

const (
	blockEdge   = 10   // lines kept from each end of a failed test's block
	blockBudget = 8192 // bytes added to a view for all blocks
	blockCost   = 128  // the omission marker a separate block brings with it
)

var (
	goPackageEnd = regexp.MustCompile(`^(?:ok|FAIL)\s+\S+(?:\s+(?:\(cached\)|[0-9.]+s|\[).*)?$`)
	goFailedTest = regexp.MustCompile(`^\s*--- FAIL: (\S+)`)

	// Start of one test's output: cargo and pytest with capture off, ctest -V.
	testStart = regexp.MustCompile(`^(?:test \S.*? \.\.\. |\S+\.py::\S|\s*Start +\d+: )`)
	testPass  = regexp.MustCompile(`(?:(?:^| )(?:ok|ignored|PASSED|SKIPPED|XFAIL|XPASS)(?:\s+\[ *\d+%\])?$|Test +#\d+: .*(?:Passed|Skipped))`)
	testFail  = regexp.MustCompile(`^(?:FAILED|ERROR)(?:\s+\[ *\d+%\])?$|\*\*\*(?:Failed|Timeout|Exception)`)

	// Explanations printed after the failure.
	cargoStdout = regexp.MustCompile(`^---- .+ stdout ----$`)
	cargoPanic  = regexp.MustCompile(`^thread '.*' .*panicked at `)
	pytestHead  = regexp.MustCompile(`^_{3,} .+ _{3,}$`)
	nodeFail    = regexp.MustCompile(`^\s*(?:✖|not ok \d+) `)
)

// markFailedBlocks sets mark on the first and last lines of each failed test's
// block, earliest blocks first, until the budget is spent.
func markFailedBlocks(lines []string, mark []bool) {
	text := make([]string, len(lines))
	for i, l := range lines {
		text[i] = strings.TrimRight(l, "\r\n")
	}
	blocks := append(goFailedBlocks(text), runnerFailedBlocks(text)...)
	slices.SortStableFunc(blocks, func(a, b []int) int { return a[0] - b[0] })
	left := blockBudget
	for _, block := range blocks {
		if len(block) > 2*blockEdge {
			block = append(block[:blockEdge:blockEdge], block[len(block)-blockEdge:]...)
		}
		left -= blockCost
		for _, i := range block {
			if !mark[i] {
				left -= len(lines[i])
			}
		}
		if left < 0 {
			return
		}
		for _, i := range block {
			mark[i] = true
		}
	}
}

// goFailedBlocks collects, per package and failed test, the lines after its
// `=== RUN/CONT/NAME` markers (verbose) or indented under its `--- FAIL:` line.
func goFailedBlocks(lines []string) [][]int {
	var blocks [][]int
	for start := 0; start < len(lines); {
		end := start
		for end < len(lines) && !goPackageEnd.MatchString(lines[end]) {
			end++
		}
		failed := map[string]*[]int{}
		var order []*[]int
		for _, l := range lines[start:end] {
			if m := goFailedTest.FindStringSubmatch(l); m != nil && failed[m[1]] == nil {
				failed[m[1]] = new([]int)
				order = append(order, failed[m[1]])
			}
		}
		var block *[]int
		marker, depth := 0, -1 // depth >= 0: inside an indented `--- FAIL:` block
		for i := start; i < end && len(order) > 0; i++ {
			l := lines[i]
			t := strings.TrimSpace(l)
			indent := len(l) - len(strings.TrimLeft(l, " \t"))
			switch {
			case strings.HasPrefix(t, "=== "):
				block, depth = nil, -1
				if f := strings.Fields(t); len(f) == 3 && f[1] != "PAUSE" {
					block, marker = failed[f[2]], i
				}
			case strings.HasPrefix(t, "--- "):
				block, depth = nil, -1
				if m := goFailedTest.FindStringSubmatch(l); m != nil {
					block, marker, depth = failed[m[1]], i, indent
				}
			case t == "PASS" || t == "FAIL" || indent <= depth:
				block = nil
			case block != nil:
				if marker >= 0 {
					*block = append(*block, marker)
					marker = -1
				}
				*block = append(*block, i)
			}
		}
		for _, b := range order {
			if len(*b) > 0 {
				blocks = append(blocks, *b)
			}
		}
		start = end + 1
	}
	return blocks
}

// runnerFailedBlocks collects the spans between a test's start line and its
// failure marker, and the explanations that follow failures.
func runnerFailedBlocks(lines []string) [][]int {
	var blocks [][]int
	add := func(from, to int) {
		b := make([]int, to-from)
		for k := range b {
			b[k] = from + k
		}
		blocks = append(blocks, b)
	}
	// until returns the first line after i that ends the explanation.
	until := func(i int, end func(string) bool) int {
		j := i + 1
		for j < len(lines) && !end(lines[j]) {
			j++
		}
		return j
	}
	open, explained := -1, 0
	for i, l := range lines {
		// The unanchored result patterns run only while a test is open.
		switch {
		case testStart.MatchString(l) && !testPass.MatchString(l):
			open = i
		case open < 0:
		case testFail.MatchString(l):
			add(open, i+1)
			open = -1
		case testPass.MatchString(l):
			open = -1
		}
		if i < explained { // already part of an explanation
			continue
		}
		end := i
		switch {
		case cargoStdout.MatchString(l):
			end = until(i, func(s string) bool { return s == "failures:" || cargoStdout.MatchString(s) })
		case cargoPanic.MatchString(l):
			end = until(i, func(s string) bool {
				return s == "" || strings.HasPrefix(s, "test ") || strings.HasPrefix(s, "note: ") || cargoPanic.MatchString(s)
			})
		case pytestHead.MatchString(l):
			end = until(i, func(s string) bool { return strings.HasPrefix(s, "===") || pytestHead.MatchString(s) })
		case nodeFail.MatchString(l):
			depth := len(l) - len(strings.TrimLeft(l, " "))
			end = until(i, func(s string) bool { return s != "" && len(s)-len(strings.TrimLeft(s, " ")) <= depth })
		}
		if end > i {
			add(i, end)
			explained = end
		}
	}
	return blocks
}
