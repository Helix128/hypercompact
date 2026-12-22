package compact

import (
	"regexp"
	"strings"
)

// A failure message often carries no diagnostic word, so the two rules below
// find it by where it sits and by how it looks.

var goFailedTest = regexp.MustCompile(`^\s*--- FAIL: (\S+)`)

// markFailedBlocks sets mark on the lines a Go runner printed under a test it
// reports as failed: after its `=== RUN/CONT/NAME` marker (verbose) or its
// `--- FAIL:` line (quiet), up to the next marker.
func markFailedBlocks(lines []string, mark []bool) {
	failed := map[string]bool{}
	for _, l := range lines {
		if m := goFailedTest.FindStringSubmatch(l); m != nil {
			failed[m[1]] = true
		}
	}
	if len(failed) == 0 {
		return
	}
	inBlock := false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "=== "):
			f := strings.Fields(t)
			inBlock = len(f) == 3 && f[1] != "PAUSE" && failed[f[2]]
		case strings.HasPrefix(t, "--- "):
			inBlock = goFailedTest.MatchString(l)
		case t == "PASS" || t == "FAIL" || goOkPkg.MatchString(l):
			inBlock = false // end of a package's test output
		case inBlock:
			mark[i] = true
		}
	}
}

// markRareShapes sets mark on lines whose shape is rare in an output dominated
// by a repeated shape, for any runner. Output with many rare lines has no group
// for them to stand out from, so nothing is marked.
func markRareShapes(lines, tmpl []string, mark []bool) {
	count := map[string]int{}
	most := 0
	for i, t := range tmpl {
		if strings.TrimSpace(lines[i]) != "" {
			count[t]++
			most = max(most, count[t])
		}
	}
	limit := most / 20
	var rare []int
	for i, t := range tmpl {
		if n := count[t]; n > 0 && n <= limit {
			rare = append(rare, i)
		}
	}
	if len(rare)*20 > len(lines) {
		return
	}
	for _, i := range rare {
		mark[i] = true
	}
}
