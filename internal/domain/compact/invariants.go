package compact

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// InvariantViolation records a single protected-class element missing from a view.
type InvariantViolation struct {
	Class   string `json:"class"`
	Missing string `json:"missing"`
}

// InvariantReport summarizes whether a candidate view preserves all protected classes.
type InvariantReport struct {
	Passed     bool                 `json:"passed"`
	Violations []InvariantViolation `json:"violations,omitempty"`
}

var (
	invExitCode     = regexp.MustCompile(`(?i)\b(?:exit\s+(?:status|code)|exited\s+with\s+code|return\s+code|status)\s*[:=]?\s*-?\d+\b`)
	invErrorLine    = regexp.MustCompile(`(?i)^.*(?:\bfatal error\b|\berror\b(?:\[[A-Z0-9]+\])?:|\bpanic:|\bexception\b|--- FAIL:|FAILED\b).*$`)
	invWarningLine  = regexp.MustCompile(`(?i)^.*(?:\bwarning\b(?:\[[A-Z0-9]+\])?:|\bwarn:\b|\bdeprecated\b).*$`)
	invFilePath     = regexp.MustCompile(`(?:^|[\s"'(\[])((?:[A-Za-z0-9_.-]+/)+[A-Za-z0-9_.-]+(?:\.[A-Za-z0-9_]+)?|[A-Za-z0-9_.-]+\.(?:go|py|rs|ts|tsx|js|jsx|json|yaml|yml|toml|md|txt|c|h|cpp|java|rb|sh))`)
	invLineCol      = regexp.MustCompile(`\b[1-9][0-9]*:[1-9][0-9]*\b`)
	invSymbol       = regexp.MustCompile("`[^`\n]+`|" + `\b[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_*][A-Za-z0-9_*()]*|::[A-Za-z0-9_]+)+\b`)
	invID           = regexp.MustCompile(`\b(?:[A-Z]{2,}_[A-Z0-9_]+|[A-Z]{2,}-[0-9]+|E[0-9]{4,}|[0-9a-f]{7,64}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\b`)
	invSemver       = regexp.MustCompile(`\bv?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?\b`)
	invNumUnit      = regexp.MustCompile(`\b-?[0-9]+(?:\.[0-9]+)?\s*(?:ms|us|ns|s|m|h|B|KB|MB|GB|TB|KiB|MiB|GiB|TiB|%)\b`)
	invNegation     = regexp.MustCompile(`(?i)\b(?:must\s+not|never|not|only|cannot|can't)\b|!=|<=|>=`)
	invAssertion    = regexp.MustCompile(`(?i)\b(?:expected\b[^\n]*\bgot\s+\S+|\bgot\b[^\n]*\bwant\s+\S+|assert[^\n]*|\bFAIL\b)`)
	invStackOffset  = regexp.MustCompile(`\+0x[0-9a-fA-F]+\b|\b0x[0-9a-fA-F]+\b`)
	invEditAnchor   = regexp.MustCompile(`^(?:--- [^\n]+|\+\+\+ [^\n]+|@@ -[0-9,]+ \+[0-9,]+ @@[^\n]*)$`)
	invDiagViewLine = regexp.MustCompile(`^(\+?[0-9]+):([1-9][0-9]*): (.+)$`)
)

// VerifyProtectedInvariants verifies that view preserves all protected classes
// present in original.
func VerifyProtectedInvariants(original, view string) InvariantReport {
	return verifyProtectedInvariants(original, view, false)
}

// VerifyLiteralInvariants checks protected evidence without codec syntax exceptions.
func VerifyLiteralInvariants(original, view string) InvariantReport {
	return verifyProtectedInvariants(original, view, true)
}

func verifyProtectedInvariants(original, view string, literal bool) InvariantReport {
	if !literal && view == original {
		return InvariantReport{Passed: true}
	}
	if !utf8.ValidString(view) || (strings.TrimSpace(original) != "" && strings.TrimSpace(view) == "") {
		return InvariantReport{
			Passed:     false,
			Violations: []InvariantViolation{{Class: "encoding", Missing: "valid non-empty UTF-8 view"}},
		}
	}

	normOriginal, normView := original, view
	if !literal {
		normOriginal = filterCollapsedSourceLines(original, view)
		normView = expandFactoredView(view)
	}

	var violations []InvariantViolation
	checkAll := func(class string, matches []string) {
		for _, m := range matches {
			if m == "" {
				continue
			}
			if !strings.Contains(normView, m) {
				violations = append(violations, InvariantViolation{Class: class, Missing: m})
			}
		}
	}

	checkAll("exit-status", invExitCode.FindAllString(normOriginal, -1))
	checkAll("errors", extractMatchingLines(normOriginal, invErrorLine))
	checkAll("warnings", extractMatchingLines(normOriginal, invWarningLine))
	checkAll("file-paths", withoutRatios(extractGroup1(normOriginal, invFilePath)))
	checkAll("line-col", invLineCol.FindAllString(normOriginal, -1))
	checkAll("symbols", invSymbol.FindAllString(normOriginal, -1))
	checkAll("ids", invID.FindAllString(normOriginal, -1))
	checkAll("semver", invSemver.FindAllString(normOriginal, -1))
	checkAll("numbers-units", invNumUnit.FindAllString(normOriginal, -1))
	checkAll("negations", invNegation.FindAllString(normOriginal, -1))
	checkAll("assertions", invAssertion.FindAllString(normOriginal, -1))
	checkAll("stack-offsets", invStackOffset.FindAllString(normOriginal, -1))
	checkAll("edit-anchors", extractMatchingLines(normOriginal, invEditAnchor))

	for _, key := range extractJSONKeys(original) {
		if !strings.Contains(normView, key) {
			violations = append(violations, InvariantViolation{Class: "json-schema", Missing: key})
		}
	}

	return InvariantReport{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

func extractMatchingLines(text string, re *regexp.Regexp) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" && re.MatchString(line) {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

var invRatio = regexp.MustCompile(`^[0-9]+(?:/[0-9]+)+$`)

// withoutRatios drops all-digit matches such as progress counters ("3/120"),
// which the path pattern captures but are not file paths.
func withoutRatios(paths []string) []string {
	out := paths[:0:0]
	for _, p := range paths {
		if !invRatio.MatchString(p) {
			out = append(out, p)
		}
	}
	return out
}

func extractGroup1(text string, re *regexp.Regexp) []string {
	matches := re.FindAllStringSubmatch(text, -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) > 1 && m[1] != "" {
			out = append(out, m[1])
		}
	}
	return out
}

func extractJSONKeys(original string) []string {
	trimmed := strings.TrimSpace(original)
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return nil
	}
	val, err := strictJSONDecode([]byte(original))
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	var keys []string
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, mv := range x {
				if _, ok := seen[k]; !ok {
					seen[k] = struct{}{}
					keys = append(keys, k)
				}
				walk(mv)
			}
		case []any:
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(val)
	return keys
}

// filterCollapsedSourceLines removes only explicitly collapsed passing test lines
// when the view contains an explicit mixed-tests/legacy omission marker, so
// passing-only durations/paths on collapsed lines do not cause false positives.
func filterCollapsedSourceLines(original, view string) string {
	if !strings.Contains(view, "[passed: ") && !strings.Contains(view, "omitted ") {
		return original
	}
	lines := strings.SplitAfter(original, "\n")
	var b strings.Builder
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !isSkipOrDiagnostic(line) && (isMixedPassingLine(line) || goRunLine.MatchString(line) || goPassLine.MatchString(line)) {
			continue
		}
		b.WriteString(line)
	}
	return b.String()
}

// expandFactoredView reconstructs factored `# root: ...` paths and `File: ...`
// diagnostic coordinates into a searchable buffer alongside the raw view.
func expandFactoredView(view string) string {
	var b strings.Builder
	b.WriteString(view)
	b.WriteByte('\n')

	var rootPrefix string
	var currentFile string
	prevLine := 0
	deltaMode := strings.Contains(view, "A +line is relative to the previous line.")

	for _, line := range strings.Split(view, "\n") {
		if strings.HasPrefix(line, "# root: ") {
			rootPrefix = strings.TrimPrefix(line, "# root: ")
			continue
		}
		if strings.HasPrefix(line, "## ") && rootPrefix != "" {
			rel := strings.TrimPrefix(line, "## ")
			b.WriteString(rootPrefix + rel + "\n")
			currentFile = rootPrefix + rel
			continue
		}
		if strings.HasPrefix(line, "File: ") {
			currentFile = strings.TrimPrefix(line, "File: ")
			prevLine = 0
			continue
		}
		if rootPrefix != "" && line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "[recover:") {
			b.WriteString(rootPrefix + line + "\n")
		}
		if currentFile != "" {
			if m := invDiagViewLine.FindStringSubmatch(line); m != nil {
				lineStr := m[1]
				if strings.HasPrefix(lineStr, "+") && deltaMode && prevLine > 0 {
					if d, err := strconv.Atoi(lineStr[1:]); err == nil {
						prevLine += d
						lineStr = strconv.Itoa(prevLine)
					}
				} else if n, err := strconv.Atoi(lineStr); err == nil {
					prevLine = n
				}
				b.WriteString(currentFile + ":" + lineStr + ":" + m[2] + ": " + m[3] + "\n")
			}
		}
	}
	return b.String()
}
