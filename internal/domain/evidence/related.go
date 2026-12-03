package evidence

import (
	"fmt"
	"math"
	"math/bits"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

func terms(text string, visit func(string)) {
	for part := range strings.FieldsFuncSeq(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}) {
		word := strings.ToLower(part)
		// Match common verb inflections in natural-language queries against
		// identifiers such as refresh_session.
		if len(word) > 6 {
			word = strings.TrimSuffix(word, "ing")
		}
		visit(word)
	}
}

// related ranks original lines by distinct query terms, downweighting terms
// that occur in many lines. It returns only exact ranges, with stable ties.
func (i Index) related(q Query, classifier *regexp.Regexp) (Results, error) {
	r := Results{Matches: []Match{}}
	keys := make(map[string]int)
	terms(q.Text, func(word string) {
		if _, ok := keys[word]; !ok {
			keys[word] = len(keys)
		}
	})
	if len(keys) == 0 || len(keys) > 64 {
		return r, fmt.Errorf("related search requires 1..64 distinct query terms")
	}

	type hit struct {
		line  int
		terms uint64
	}
	var hits []hit
	var frequency [64]int
	lines := 0
	for n := range i.lineCount() {
		line := i.line(n)
		if classifier != nil && !classifier.MatchString(line) {
			continue
		}
		lines++
		var matched uint64
		terms(line, func(word string) {
			if term, ok := keys[word]; ok {
				matched |= uint64(1) << term
			}
		})
		if matched != 0 {
			hits = append(hits, hit{line: n, terms: matched})
			for remaining := matched; remaining != 0; remaining &= remaining - 1 {
				frequency[bits.TrailingZeros64(remaining)]++
			}
		}
	}
	var weights [64]float64
	for k, n := range frequency {
		weights[k] = math.Log1p(float64(lines-n) / (float64(n) + 1))
	}
	type rankedHit struct {
		line  int
		score float64
	}
	top := make([]rankedHit, 0, min(q.Limit, len(hits)))
	for _, h := range hits {
		var score float64
		for remaining := h.terms; remaining != 0; remaining &= remaining - 1 {
			score += weights[bits.TrailingZeros64(remaining)]
		}
		if len(top) == q.Limit && score <= top[len(top)-1].score {
			continue
		}
		// Insert after equal scores to preserve original line order.
		pos := sort.Search(len(top), func(k int) bool { return top[k].score < score })
		if len(top) < q.Limit {
			top = append(top, rankedHit{})
		}
		copy(top[pos+1:], top[pos:])
		top[pos] = rankedHit{line: h.line, score: score}
	}
	remaining := maxTextBytes
	for _, h := range top {
		m, size := i.rangeMatch(h.line, q.Context)
		if size > remaining {
			break
		}
		r.Matches = append(r.Matches, m)
		remaining -= size
	}
	return r, nil
}
