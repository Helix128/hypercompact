package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

func compactByKind(kind, original, id, recoverCmd string) string {
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	switch kind {
	case "structured":
		return foldStructured(original, id, recoverCmd)
	case "search":
		return foldSearch(original, id, recoverCmd)
	case "web":
		return foldWeb(original, id, recoverCmd)
	default:
		return foldWithRecover(original, id, recoverCmd)
	}
}

var (
	goRunLine  = regexp.MustCompile(`^=== RUN   ([^\s]+)\n$`)
	goPassLine = regexp.MustCompile(`^--- PASS: ([^\s]+) \([0-9.]+s\)\n$`)
	goOkPkg    = regexp.MustCompile(`^ok\s+\S+`)
	pytestLine = regexp.MustCompile(`^([^\s]+::[^\s]+) PASSED(?:\s+\[[0-9 %]+\])?\n$`)
	pytestSum  = regexp.MustCompile(`^=+ .*[1-9][0-9]* passed.* in [0-9.]+s =+\n?$`)
	jsTestLine = regexp.MustCompile(`^\s*(?:✓|PASS)\s+(.+?)(?:\s+\([0-9]+(?:\.[0-9]+)?\s*(?:ms|s)\))?\n$`)
	dockerStep = regexp.MustCompile(`^#\d+ \[\d+/\d+\] `)
)

func hasDiagnostic(line string) bool {
	low := strings.ToLower(line)
	for _, kw := range []string{"warning", "error", "fail", "panic", "fatal", "denied", "conflict", "exception", "deprecated"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func passingGoTests(lines []string, start int) (int, []string) {
	if start+8 >= len(lines) || !strings.HasPrefix(lines[start], "=== RUN   ") {
		return 0, nil
	}
	var names []string
	i := start
	for i+1 < len(lines) {
		mRun := goRunLine.FindStringSubmatch(lines[i])
		mPass := goPassLine.FindStringSubmatch(lines[i+1])
		if mRun == nil || mPass == nil || mRun[1] != mPass[1] {
			break
		}
		names = append(names, mRun[1])
		i += 2
	}
	if len(names) < 4 || i >= len(lines) || lines[i] != "PASS\n" {
		return 0, nil
	}
	if i+1 < len(lines) && goOkPkg.MatchString(lines[i+1]) {
		return i, names
	}
	return 0, nil
}

func passingPytest(lines []string, start int) (int, []string) {
	if start+4 >= len(lines) || !strings.Contains(lines[start], " PASSED") {
		return 0, nil
	}
	var names []string
	i := start
	for i < len(lines) {
		m := pytestLine.FindStringSubmatch(lines[i])
		if m == nil {
			break
		}
		names = append(names, m[1])
		i++
	}
	if len(names) < 4 {
		return 0, nil
	}
	k := i
	for k < len(lines) && (lines[k] == "\n" || lines[k] == "") {
		k++
	}
	if k < len(lines) && pytestSum.MatchString(lines[k]) && !hasDiagnostic(lines[k]) {
		return i, names
	}
	return 0, nil
}

func passingJSTests(lines []string, start int) (int, []string) {
	var names []string
	i := start
	for i < len(lines) {
		if hasDiagnostic(lines[i]) {
			return 0, nil
		}
		m := jsTestLine.FindStringSubmatch(lines[i])
		if m == nil {
			break
		}
		names = append(names, strings.TrimSpace(m[1]))
		i++
	}
	if len(names) < 4 {
		return 0, nil
	}
	return i, names
}

func isBenignProgressLine(line string) bool {
	if !strings.HasSuffix(line, "\n") || strings.HasSuffix(line, "\r\n") || hasDiagnostic(line) {
		return false
	}
	for _, prefix := range []string{
		"   Compiling ",
		"    Checking ",
		"   Downloading ",
		"    Updating ",
		"  Downloaded ",
		"Collecting ",
		"Using cached ",
		"npm http fetch ",
	} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return dockerStep.MatchString(line)
}

func benignBuildProgress(lines []string, start int) int {
	if !isBenignProgressLine(lines[start]) {
		return start
	}
	i := start + 1
	for i < len(lines) && isBenignProgressLine(lines[i]) {
		i++
	}
	return i
}

// strictJSONDecode parses JSON while rejecting duplicate object keys and trailing tokens.
func strictJSONDecode(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeStrictValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing JSON data")
	}
	return v, nil
}

func decodeStrictValue(dec *json.Decoder, depth int) (any, error) {
	if depth > 64 {
		return nil, fmt.Errorf("nesting too deep")
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim {
		return tok, nil
	}
	switch delim {
	case '{':
		m := make(map[string]any)
		for dec.More() {
			kTok, err := dec.Token()
			k, ok := kTok.(string)
			if err != nil || !ok {
				return nil, fmt.Errorf("invalid key")
			}
			if _, exists := m[k]; exists {
				return nil, fmt.Errorf("duplicate key %q", k)
			}
			val, err := decodeStrictValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			m[k] = val
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return m, nil
	case '[':
		var arr []any
		for dec.More() {
			val, err := decodeStrictValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("unexpected delimiter")
	}
}

func uniformTable(rows []any, id, recoverCmd string) (string, bool) {
	if len(rows) < 12 {
		return "", false
	}
	first, ok := rows[0].(map[string]any)
	if !ok || len(first) == 0 || len(first) > 16 {
		return "", false
	}
	keys := make([]string, 0, len(first))
	for k := range first {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	fmt.Fprintf(&b, "# [hypercompact: %d uniform records; recover: %s %s]\n", len(rows), recoverCmd, id)
	b.WriteString(strings.Join(keys, "\t"))
	b.WriteByte('\n')
	for _, r := range rows {
		obj, ok := r.(map[string]any)
		if !ok || len(obj) != len(keys) {
			return "", false
		}
		for idx, k := range keys {
			val, exists := obj[k]
			if !exists {
				return "", false
			}
			var cell string
			switch v := val.(type) {
			case nil:
				cell = "null"
			case bool:
				if v {
					cell = "true"
				} else {
					cell = "false"
				}
			case json.Number:
				cell = v.String()
			case string:
				if strings.ContainsAny(v, "\t\r\n") {
					return "", false
				}
				cell = v
			default:
				return "", false
			}
			if idx > 0 {
				b.WriteByte('\t')
			}
			b.WriteString(cell)
		}
		b.WriteByte('\n')
	}
	return b.String(), true
}

func foldStructured(original, id, recoverCmd string) string {
	val, err := strictJSONDecode([]byte(original))
	if err != nil {
		return original
	}
	var compactBuf bytes.Buffer
	if err := json.Compact(&compactBuf, []byte(original)); err != nil {
		return original
	}
	best := compactBuf.String() + fmt.Sprintf("\n[hypercompact: minified JSON; recover: %s %s]\n", recoverCmd, id)

	if arr, ok := val.([]any); ok {
		if tbl, ok := uniformTable(arr, id, recoverCmd); ok && len(tbl) < len(best) {
			best = tbl
		}
	} else if obj, ok := val.(map[string]any); ok {
		for k, v := range obj {
			if arr, ok := v.([]any); ok {
				if tbl, ok := uniformTable(arr, id, recoverCmd); ok && len(obj) <= 3 {
					var hdr strings.Builder
					for okk, ov := range obj {
						if okk == k {
							continue
						}
						enc, _ := json.Marshal(ov)
						fmt.Fprintf(&hdr, "# %s: %s\n", okk, enc)
					}
					cand := hdr.String() + tbl
					if len(cand) < len(best) {
						best = cand
					}
				}
				break
			}
		}
	}
	if len(best) >= len(original) {
		return original
	}
	return best
}

var grepHitLine = regexp.MustCompile(`^([^\s:][^:]*):(\d+:.*)$`)

func foldSearch(original, id, recoverCmd string) string {
	lines := strings.Split(strings.TrimSuffix(original, "\n"), "\n")
	if len(lines) < 12 {
		return original
	}
	// 1. Try Grep <path>:<line>:<content> grouping.
	var grepOut strings.Builder
	grepHits := 0
	lastPath := ""
	allGrep := true
	for _, line := range lines {
		if line == "" {
			continue
		}
		m := grepHitLine.FindStringSubmatch(line)
		if m == nil {
			allGrep = false
			break
		}
		grepHits++
		if m[1] != lastPath {
			fmt.Fprintf(&grepOut, "## %s\n", m[1])
			lastPath = m[1]
		}
		grepOut.WriteString(m[2])
		grepOut.WriteByte('\n')
	}
	if allGrep && grepHits >= 12 {
		header := fmt.Sprintf("[hypercompact: grouped %d grep hits by file; recover: %s %s]\n", grepHits, recoverCmd, id)
		cand := header + grepOut.String()
		if len(cand) < len(original) {
			return cand
		}
	}

	// 2. Try Glob file list grouping by parent directory.
	byDir := make(map[string][]string)
	var dirs []string
	validPaths := 0
	for _, line := range lines {
		if line == "" {
			continue
		}
		if strings.ContainsAny(line, " \t") || !strings.Contains(line, "/") {
			return original
		}
		dir := filepath.Dir(line)
		base := filepath.Base(line)
		if _, exists := byDir[dir]; !exists {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], base)
		validPaths++
	}
	if validPaths >= 12 && len(dirs) < validPaths {
		var b strings.Builder
		fmt.Fprintf(&b, "[hypercompact: grouped %d paths across %d directories; recover: %s %s]\n", validPaths, len(dirs), recoverCmd, id)
		for _, dir := range dirs {
			fmt.Fprintf(&b, "%s/:\n", dir)
			for _, f := range byDir[dir] {
				fmt.Fprintf(&b, "  %s\n", f)
			}
		}
		if b.Len() < len(original) {
			return b.String()
		}
	}
	return original
}

func foldWeb(original, id, recoverCmd string) string {
	lines := strings.SplitAfter(original, "\n")
	var b strings.Builder
	blanks := 0
	changed := false
	for i := 0; i < len(lines); {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			blanks++
			if blanks <= 1 {
				b.WriteByte('\n')
			} else {
				changed = true
			}
			i++
			continue
		}
		blanks = 0
		j := i + 1
		if !hasDiagnostic(lines[i]) {
			for j < len(lines) && lines[j] == lines[i] {
				j++
			}
		}
		if j-i >= 4 {
			changed = true
			b.WriteString(lines[i])
			fmt.Fprintf(&b, "[hypercompact: omitted %d repeated lines, original lines %d-%d; recover: %s %s]\n", j-i-2, i+2, j-1, recoverCmd, id)
			b.WriteString(lines[j-1])
		} else {
			for k := i; k < j; k++ {
				b.WriteString(lines[k])
			}
		}
		i = j
	}
	if !changed {
		return original
	}
	return b.String() + fmt.Sprintf("[hypercompact: compacted web boilerplate; recover: %s %s]\n", recoverCmd, id)
}
