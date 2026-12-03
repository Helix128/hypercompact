package compact

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// PathPrefixV1 is the versioned kind for common directory prefix factoring.
const PathPrefixV1 = "codec/v1/path-prefix"

func pathPrefixView(original, pointer string) (string, bool) {
	if !utf8.ValidString(original) {
		return "", false
	}
	trimmed := strings.TrimSuffix(original, "\n")
	if trimmed == "" {
		return "", false
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) < 5 {
		return "", false
	}

	paths := make([]string, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		if strings.ContainsAny(line, " \t") || !strings.Contains(line, "/") {
			return "", false
		}
		paths = append(paths, line)
	}
	if len(paths) < 5 {
		return "", false
	}

	prefix := longestCommonDirPrefix(paths)
	if len(prefix) < 8 {
		return "", false
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# path-prefix (%d paths)\n", len(paths))
	fmt.Fprintf(&b, "# root: %s\n", prefix)
	for _, p := range paths {
		rel := strings.TrimPrefix(p, prefix)
		if rel == "" {
			rel = p
		}
		b.WriteString(rel)
		b.WriteByte('\n')
	}

	out := strings.TrimSuffix(b.String(), "\n") + pointer
	if len(out) >= len(original) {
		return "", false
	}
	return out, true
}

func longestCommonDirPrefix(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	prefix := filepath.Dir(paths[0])
	if prefix == "." || prefix == "/" {
		return ""
	}
	prefix += "/"
	for _, p := range paths[1:] {
		for prefix != "" && !strings.HasPrefix(p, prefix) {
			trimmed := strings.TrimSuffix(prefix, "/")
			idx := strings.LastIndexByte(trimmed, '/')
			if idx <= 0 {
				return ""
			}
			prefix = trimmed[:idx+1]
		}
	}
	return prefix
}
