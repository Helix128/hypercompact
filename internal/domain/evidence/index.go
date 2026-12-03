// Package evidence provides bounded views of verified tool artifacts.
package evidence

import (
	"fmt"
	"regexp"
	"strings"
)

var classifiers = map[string]*regexp.Regexp{
	"diagnostics": regexp.MustCompile(`(?i)\b(?:errors?|warnings?|failed|failure|panic|exception|fatal|traceback|assertionerror)\b`),
	"paths":       regexp.MustCompile(`(?:[\w.~-]+[/\\])+[\w.~-]+|\b[\w-]+\.(?:go|rs|py|js|ts|json|java|c|cpp|h|md|toml|yaml|yml):[0-9]+`),
	"symbols":     regexp.MustCompile(`\b(?:func|def|fn|class|type|interface|struct)\s+[\w$]+|\b[\w$]+(?:(?:::|\.)[\w$]+)*\(`),
}

type Index struct {
	original string
	offsets  []int
}

func New(original string) Index {
	offsets := make([]int, 1, strings.Count(original, "\n")+2)
	for start := 0; start < len(original); {
		newline := strings.IndexByte(original[start:], '\n')
		if newline < 0 {
			offsets = append(offsets, len(original))
			break
		}
		start += newline + 1
		offsets = append(offsets, start)
	}
	return Index{original: original, offsets: offsets}
}

func (i Index) lineCount() int { return max(0, len(i.offsets)-1) }

func (i Index) line(n int) string {
	return i.original[i.offsets[n]:i.offsets[n+1]]
}

type Facts struct {
	Bytes          int            `json:"bytes"`
	Lines          int            `json:"lines"`
	CandidateLines map[string]int `json:"candidate_lines"`
}

func (i Index) Facts() Facts {
	f := Facts{len(i.original), i.lineCount(), make(map[string]int, len(classifiers))}
	for kind, re := range classifiers {
		count := 0
		for n := range i.lineCount() {
			if re.MatchString(i.line(n)) {
				count++
			}
		}
		f.CandidateLines[kind] = count
	}
	return f
}

type Query struct {
	Text                  string
	Regex, Related        bool
	Kind                  string
	After, Limit, Context int
}

type Match struct {
	Line         int    `json:"line"`
	First        int    `json:"first"`
	Last         int    `json:"last"`
	Text         string `json:"text,omitempty"`
	OmittedBytes int    `json:"omitted_bytes,omitempty"`
}

type Results struct {
	Matches   []Match `json:"matches"`
	NextAfter int     `json:"next_after,omitempty"`
}

func (i Index) Search(q Query) (Results, error) {
	r := Results{Matches: []Match{}}
	if q.After < 0 || q.Limit < 1 || q.Limit > 50 || q.Context < 0 || q.Context > 20 {
		return r, fmt.Errorf("require --after >= 0, --limit 1..50 and --context 0..20")
	}
	if (q.Text == "" && q.Kind == "") || len(q.Text) > 4096 {
		return r, fmt.Errorf("require a query (up to 4096 bytes) or --kind")
	}
	classifier, ok := classifiers[q.Kind]
	if q.Kind != "" && !ok {
		return r, fmt.Errorf("unknown evidence kind %q", q.Kind)
	}
	if q.Related {
		if q.Regex || q.After != 0 {
			return r, fmt.Errorf("related search cannot be combined with regex or line pagination")
		}
		return i.related(q, classifier)
	}
	match := func(line string) bool { return strings.Contains(line, q.Text) }
	if q.Regex {
		re, err := regexp.Compile(q.Text)
		if err != nil {
			return r, err
		}
		match = re.MatchString
	}
	remaining := maxTextBytes
	for n := q.After; n < i.lineCount(); n++ {
		line := strings.TrimSuffix(i.line(n), "\n")
		if (classifier != nil && !classifier.MatchString(line)) || !match(line) {
			continue
		}
		if len(r.Matches) == q.Limit {
			r.NextAfter = r.Matches[len(r.Matches)-1].Line
			break
		}
		m, size := i.rangeMatch(n, q.Context)
		if size > remaining {
			r.NextAfter = r.Matches[len(r.Matches)-1].Line
			return r, nil
		}
		remaining -= size
		r.Matches = append(r.Matches, m)
	}
	return r, nil
}

const maxTextBytes = 8192

func (i Index) rangeMatch(n, context int) (Match, int) {
	first, last := max(0, n-context), min(i.lineCount(), n+context+1)
	m := Match{Line: n + 1, First: first + 1, Last: last}
	start, end := i.offsets[first], i.offsets[last]
	size := end - start
	if size > maxTextBytes {
		m.OmittedBytes = size
		return m, 0
	}
	m.Text = i.original[start:end]
	return m, size
}
