package compact

import (
	"fmt"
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
	ansiColor    = regexp.MustCompile("\x1b\\[[0-9;]*m")
	goPackageEnd = regexp.MustCompile(`^(?:ok|FAIL)\s+\S+(?:\s+(?:\(cached\)|[0-9.]+s|\[).*)?$`)
	goFailedTest = regexp.MustCompile(`^\s*--- FAIL: (\S+)`)

	// Start of one test's output: cargo and pytest with capture off, ctest.
	cargoStart  = regexp.MustCompile(`^test \S.*? \.\.\. `)
	pytestStart = regexp.MustCompile(`^\S+\.py::\S`)
	ctestStart  = regexp.MustCompile(`^\s*Start +\d+: `)
	testPass    = regexp.MustCompile(`(?:(?:^| )(?:ok|ignored|PASSED|SKIPPED|XFAIL|XPASS)(?:\s+\[ *\d+%\])?$|Test +#\d+: .*(?:Passed|Skipped))`)
	testFail    = regexp.MustCompile(`^(?:FAILED|ERROR)(?:\s+\[ *\d+%\])?$`)
	ctestFail   = regexp.MustCompile(`^\s*\d+/\d+ Test +#\d+: .*\*\*\*(?:Failed|Exception|Timeout|Not Run)`)
	ctestNext   = regexp.MustCompile(`^(?:\s*Start +\d+: |\s*\d+/\d+ Test +#|test \d+$|\d+% tests passed|The following tests)`)

	// Explanations printed after the failure.
	cargoStdout = regexp.MustCompile(`^---- .+ stdout ----$`)
	cargoPanic  = regexp.MustCompile(`^thread '(.*)' .*panicked at `)
	pytestHead  = regexp.MustCompile(`^_{3,} .+ _{3,}$`)
	cargoShould = regexp.MustCompile(`^test (\S+) - should panic \.\.\. `)
	specFail    = regexp.MustCompile(`^\s*✖ `)
	tapFail     = regexp.MustCompile(`^\s*not ok \d+ `)

	// A runner's markers count only when its own frame is in the output too;
	// ordinary logs use the same shapes.
	cargoFrame  = regexp.MustCompile(`^running \d+ tests?$`)
	cargoFail   = regexp.MustCompile(`^(?:test result: FAILED\.|(?:test \S.* \.\.\. )?FAILED$)`)
	pytestFrame = regexp.MustCompile(`^=+ (?:FAILURES|ERRORS|(?:\d+ \w+, )*[1-9]\d* (?:failed|errors?)\b.* in [0-9.]+s.*) =+$`)
	ctestFrame  = regexp.MustCompile(`^\s*\d+/\d+ Test +#\d+: `)
	specFrame   = regexp.MustCompile(`^ℹ fail [1-9]`)
	tapPlan     = regexp.MustCompile(`^(?:TAP version \d|1\.\.\d+$)`)
	tapCount    = regexp.MustCompile(`^# fail +[1-9]`)
)

// plainLines drops line endings and colours, which no marker includes.
func plainLines(lines []string) []string {
	text := make([]string, len(lines))
	for i, l := range lines {
		text[i] = ansiColor.ReplaceAllString(strings.TrimRight(l, "\r\n"), "")
	}
	return text
}

// markFailedBlocks sets mark on the first and last lines of each failed test's
// block, earliest blocks first, until the budget is spent.
func markFailedBlocks(lines []string, mark []bool) {
	text := plainLines(lines)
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
		// The package line, or a final FAIL, must report the failure too.
		reported := end < len(lines) && strings.HasPrefix(lines[end], "FAIL") ||
			slices.Contains(lines[start:end], "FAIL")
		failed := map[string]*[]int{}
		var order []*[]int
		for _, l := range lines[start:end] {
			if m := goFailedTest.FindStringSubmatch(l); m != nil && failed[m[1]] == nil && reported {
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
	has := func(re *regexp.Regexp) bool { return slices.ContainsFunc(lines, re.MatchString) }
	cargo, pytest, ctest := has(cargoFrame) && has(cargoFail), has(pytestFrame), has(ctestFrame)
	spec, tap := has(specFrame), has(tapPlan) && has(tapCount)
	// The panic a `should_panic` test expects explains no failure.
	expected := map[string]bool{}
	for _, l := range lines {
		if m := cargoShould.FindStringSubmatch(l); cargo && m != nil {
			expected[m[1]] = !strings.HasSuffix(l, " FAILED")
		}
	}
	open, explained := -1, 0
	for i, l := range lines {
		// The unanchored result patterns run only while a test is open.
		switch {
		case ctest && ctestFail.MatchString(l):
			// --output-on-failure prints the test's output below this line.
			end := until(i, ctestNext.MatchString)
			for end > i+1 && lines[end-1] == "" {
				end--
			}
			if open >= 0 {
				add(open, end)
			} else if end > i+1 {
				add(i, end)
			}
			open = -1
		case (cargo && cargoStart.MatchString(l) || pytest && pytestStart.MatchString(l) ||
			ctest && ctestStart.MatchString(l)) && !testPass.MatchString(l):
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
		case cargo && cargoStdout.MatchString(l):
			end = until(i, func(s string) bool { return s == "failures:" || cargoStdout.MatchString(s) })
		case cargo && cargoPanic.MatchString(l) && !expected[cargoPanic.FindStringSubmatch(l)[1]]:
			end = until(i, func(s string) bool {
				return s == "" || strings.HasPrefix(s, "test ") || strings.HasPrefix(s, "note: ") || cargoPanic.MatchString(s)
			})
		case pytest && pytestHead.MatchString(l):
			end = until(i, func(s string) bool { return strings.HasPrefix(s, "===") || pytestHead.MatchString(s) })
		case spec && specFail.MatchString(l) || tap && tapFail.MatchString(l):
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

// Lines that name a test together with its outcome, or start its output, each
// in the runner's whole form: ordinary logs start the same way.
var (
	goStarted    = regexp.MustCompile(`^\s*=== (?:RUN|PAUSE|CONT|NAME) +(\S+)$`)
	goEnded      = regexp.MustCompile(`^\s*--- (PASS|SKIP|FAIL): (\S+) \([0-9.]+s\)$`)
	specStarted  = regexp.MustCompile(`^\s*▶ (.+)$`)
	specEnded    = regexp.MustCompile(`^\s*(✔|﹣|✖) (.+?) \([0-9.]+ms\)( # .*)?$`)
	tapStarted   = regexp.MustCompile(`^\s*# Subtest: (.+)$`)
	tapEnded     = regexp.MustCompile(`^\s*(ok|not ok) \d+ - (.+?)( # .*)?$`)
	tapDetail    = regexp.MustCompile(`^\s+(?:duration_ms: [0-9.]+|type: '(?:test|suite)')$`)
	ctestStarted = regexp.MustCompile(`^\s*Start +(\d+): `)
	ctestPassed  = regexp.MustCompile(`^\s*\d+/\d+ Test +#(\d+): .*(Passed|\*\*\*Skipped) +[0-9.]+ sec$`)

	// cargo and pytest put the outcome on the test's line, or alone later.
	ownStatus  = regexp.MustCompile(`^(?:ok|ignored(?:, .*)?|PASSED|SKIPPED|XFAIL|XPASS)(?: \(.*\))?(?:\s+\[ *\d+%\])?$`)
	cargoEnded = regexp.MustCompile(`^test \S.*? \.\.\. (ok|ignored(?:, .*)?)(?: <[0-9.]+s>)?$`)
	pytestDone = regexp.MustCompile(`^\S+\.py::(?:[^ \[]|\[[^\]]*\])+ (PASSED|SKIPPED|XFAIL|XPASS)(?: \(.*\))?(?:\s+\[ *\d+%\])?$`)
)

// What a line says about a test. The order matters: a name that passed once and
// was skipped once takes the lower one.
const (
	unmarked    uint8 = iota
	unlisted          // of a passed or skipped test: not named among left out lines
	wholePassed       // nothing but a passed test's: a block of them may be left out
)

// passedLines grades the lines that a runner's own format gives to a passed or
// skipped test, in output that holds that runner's frame and a failure. A line
// whose outcome is unclear stays unmarked.
func passedLines(lines []string) []uint8 {
	text := plainLines(lines)
	mark := make([]uint8, len(text))
	has := func(re *regexp.Regexp) bool { return slices.ContainsFunc(text, re.MatchString) }

	if slices.ContainsFunc(text, func(l string) bool { return l == "FAIL" || strings.HasPrefix(l, "FAIL\t") }) {
		// The same name may fail in another package.
		for start, end := 0, 0; start < len(text); start = end + 1 {
			for end = start; end < len(text) && !goPackageEnd.MatchString(text[end]); end++ {
			}
			markNamed(text[start:end], mark[start:end], goStarted, goEnded, "FAIL", "PASS")
		}
	}
	if has(specFrame) {
		markNamed(text, mark, specStarted, specEnded, "✖", "✔")
	}
	if has(tapPlan) && has(tapCount) {
		markNamed(text, mark, tapStarted, tapEnded, "not ok", "ok")
		// The details node prints under a result go with it.
		for i := 0; i+1 < len(text); i++ {
			if mark[i] != wholePassed || !tapEnded.MatchString(text[i]) || strings.TrimSpace(text[i+1]) != "---" {
				continue
			}
			end := i + 2
			for end < len(text) && tapDetail.MatchString(text[end]) {
				end++
			}
			if end < len(text) && strings.TrimSpace(text[end]) == "..." {
				for k := i + 1; k <= end; k++ {
					mark[k] = wholePassed
				}
			}
		}
	}
	if has(ctestFail) {
		passed := map[string]uint8{}
		for i, l := range text {
			if m := ctestPassed.FindStringSubmatch(l); m != nil {
				mark[i] = unlisted
				if m[2] == "Passed" {
					mark[i] = wholePassed
				}
				passed[m[1]] = mark[i]
			}
		}
		for i, l := range text {
			if m := ctestStarted.FindStringSubmatch(l); m != nil {
				mark[i] = passed[m[1]]
			}
		}
	}
	if has(cargoFrame) && has(cargoFail) {
		markOpened(text, mark, cargoStart, cargoEnded, "failures:")
	}
	if has(pytestFrame) {
		markOpened(text, mark, pytestStart, pytestDone, "===")
	}
	return mark
}

// markNamed handles runners that repeat a test's name with its outcome: ended
// captures the outcome, the name and, if the runner adds one, a directive.
func markNamed(text []string, mark []uint8, started, ended *regexp.Regexp, failure, success string) {
	passed, failed := map[string]uint8{}, map[string]bool{}
	for i, l := range text {
		m := ended.FindStringSubmatch(l)
		switch {
		case m == nil:
		case m[1] == failure:
			failed[m[2]] = true
		default:
			level := unlisted
			if m[1] == success && (len(m) < 4 || m[3] == "") {
				level = wholePassed
			}
			mark[i] = level
			if had, ok := passed[m[2]]; !ok || level < had {
				passed[m[2]] = level
			}
		}
	}
	for i, l := range text {
		if m := started.FindStringSubmatch(l); m != nil && !failed[m[1]] && passed[m[1]] != unmarked {
			mark[i] = passed[m[1]]
		}
	}
}

// markOpened handles runners that name a test once, on the line that opens its
// output. Its outcome is on that line or alone on a later one. A line that also
// carries output of the test is never wholly the runner's.
func markOpened(text []string, mark []uint8, start, done *regexp.Regexp, closing string) {
	open, level, failed := -1, unmarked, false
	settle := func() {
		if open >= 0 && !failed {
			mark[open] = level
		}
		open = -1
	}
	for i, l := range text {
		switch {
		case start.MatchString(l):
			settle()
			open, level, failed = i, unmarked, false
			if m := done.FindStringSubmatch(l); m != nil {
				level = unlisted
				if m[1] == "ok" || m[1] == "PASSED" {
					level = wholePassed
				}
			}
		case strings.HasPrefix(l, closing):
			settle()
		case ownStatus.MatchString(l):
			level = max(level, unlisted)
		case testFail.MatchString(l):
			failed = true
		}
	}
	settle()
}

// passedBlock returns the end of the run of wholly passed lines at i and the
// marker that stands for it, empty when the lines are no longer than a marker.
func passedBlock(lines []string, passed []uint8, i int, id, recoverCmd string) (int, string) {
	end, size := i, 0
	for end < len(lines) && passed[end] == wholePassed {
		size += len(lines[end])
		end++
	}
	marker := fmt.Sprintf("[hypercompact: omitted %d passing test lines (original lines %d-%d); recover: %s %s --lines %d:%d]\n",
		end-i, i+1, end, recoverCmd, id, i+1, end)
	if len(marker) >= size {
		marker = ""
	}
	return end, marker
}
