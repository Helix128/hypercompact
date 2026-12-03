package compact

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// SearchGroupedV1 is the versioned kind for grouped grep/ripgrep search hits.
const SearchGroupedV1 = "codec/v1/search-grouped"

func searchGroupedView(original, pointer string) (string, bool) {
	if !utf8.ValidString(original) {
		return "", false
	}
	trimmed := strings.TrimSuffix(original, "\n")
	if trimmed == "" {
		return "", false
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) < 4 {
		return "", false
	}

	type hit struct {
		path string
		rest string
	}
	hits := make([]hit, 0, len(lines))
	paths := make([]string, 0, len(lines))
	seen := make(map[string]int)
	hasRepeat := false

	for _, line := range lines {
		if line == "" {
			continue
		}
		m := grepHitLine.FindStringSubmatch(line)
		if m == nil {
			m = grepPathHit.FindStringSubmatch(line)
		}
		if m == nil {
			return "", false
		}
		p := m[1]
		hits = append(hits, hit{path: p, rest: m[2]})
		paths = append(paths, p)
		seen[p]++
		if seen[p] >= 2 {
			hasRepeat = true
		}
	}
	if len(hits) < 4 {
		return "", false
	}
	prefix := commonDirPrefix(paths)
	if !hasRepeat && prefix == "" {
		return "", false
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# search-grouped (%d hits)\n", len(hits))
	if prefix != "" {
		fmt.Fprintf(&b, "# root: %s\n", prefix)
	}
	lastPath := ""
	for _, h := range hits {
		if h.path != lastPath {
			rel := strings.TrimPrefix(h.path, prefix)
			if rel == "" {
				rel = h.path
			}
			fmt.Fprintf(&b, "## %s\n", rel)
			lastPath = h.path
		}
		b.WriteString(h.rest)
		b.WriteByte('\n')
	}

	out := strings.TrimSuffix(b.String(), "\n") + pointer
	if len(out) >= len(original) {
		return "", false
	}
	return out, true
}
