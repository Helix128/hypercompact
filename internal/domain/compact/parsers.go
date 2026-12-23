package compact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
)

func compactEnough(original, view string) bool {
	return strings.Contains(view, "recover: ") && smallEnough(original, len(view))
}

func smallEnough(original string, size int) bool {
	return size+512 <= len(original) && size*5 <= len(original)*4
}

func Compact(kind, original, id, recoverCmd string) string {
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	switch kind {
	case "auto":
		return foldAuto(original, id, recoverCmd)
	case "mcp":
		if cand := foldStructured(original, id, recoverCmd); compactEnough(original, cand) {
			return cand
		}
		return foldAuto(original, id, recoverCmd)
	case "structured":
		return foldStructured(original, id, recoverCmd)
	case "search":
		if cand := foldSearch(original, id, recoverCmd); compactEnough(original, cand) {
			return cand
		}
		if len(original) >= 12288 {
			return foldGeneric(original, id, recoverCmd)
		}
		return original
	case "web":
		if cand := foldWeb(original, id, recoverCmd); compactEnough(original, cand) {
			return cand
		}
		return foldGeneric(original, id, recoverCmd)
	case "failing-test":
		return foldFailingTests(original, id, recoverCmd)
	case "ast":
		return foldASTSkeleton(original, id, recoverCmd)
	default:
		return foldWithRecover(original, id, recoverCmd)
	}
}

func foldAuto(original, id, recoverCmd string) string {
	if view, ok := foldListing(original, id, recoverCmd); ok {
		return view
	}
	if cand := foldWithRecover(original, id, recoverCmd); compactEnough(original, cand) {
		return cand
	}
	trimmed := bytes.TrimSpace([]byte(original))
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		if cand := foldStructured(original, id, recoverCmd); compactEnough(original, cand) {
			return cand
		}
	}
	if cand := foldDiagnostics(original, id, recoverCmd); compactEnough(original, cand) {
		return cand
	}
	if cand := foldSearch(original, id, recoverCmd); compactEnough(original, cand) {
		return cand
	}
	if cand := foldGeneric(original, id, recoverCmd); compactEnough(original, cand) {
		return cand
	}
	return original
}

// foldDiagnostics applies the lossless columnar compiler-diagnostics view on
// the default (non-router) path; it returns original when the output is not
// purely file:line:col diagnostics.
func foldDiagnostics(original, id, recoverCmd string) string {
	if cand, ok := diagnosticsColumnarView(original, fmt.Sprintf("[recover: %s %s]\n", recoverCmd, id), true); ok {
		return cand
	}
	return original
}

var (
	goRunLine     = regexp.MustCompile(`^=== RUN   ([^\s]+)\n$`)
	goPassLine    = regexp.MustCompile(`^--- PASS: ([^\s]+) \([0-9.]+s\)\n$`)
	goOkPkg       = regexp.MustCompile(`^ok\s+\S+`)
	pytestLine    = regexp.MustCompile(`^([^\s]+::[^\s]+) PASSED(?:\s+\[[0-9 %]+\])?\n$`)
	pytestSum     = regexp.MustCompile(`^=+ .*[1-9][0-9]* passed.* in [0-9.]+s =+\n?$`)
	jsTestLine    = regexp.MustCompile(`^\s*(?:✓|PASS)\s+(.+?)(?:\s+\([0-9]+(?:\.[0-9]+)?\s*(?:ms|s)\))?\n$`)
	cargoPassLine = regexp.MustCompile(`^test [^\s]+ \.\.\. ok\n$`)
	dockerStep    = regexp.MustCompile(`^#\d+ \[\d+/\d+\] `)
)

// compilerLoc marks file:line:col: messages (e.g. `undefined: foo`) that carry no
// diagnostic keyword but are still compiler diagnostics.
var compilerLoc = regexp.MustCompile(`^[^\s:]+:\d+:\d+: `)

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

var (
	grepHitLine = regexp.MustCompile(`^([^\s:][^:]*):(\d+:.*)$`)
	grepPathHit = regexp.MustCompile(`^([^\s:][^:]*/[^\s:]*):(.*)$`)
)

// logStamp matches a leading ISO date or HH:MM clock, which grepHitLine would
// otherwise read as "<path>:<line>:" in timestamped logs.
var logStamp = regexp.MustCompile(`^(?:\d{4}-\d\d-\d\d|\d{1,2}$)`)

// grepMatch splits a grep hit into path and rest, rejecting timestamp prefixes.
func grepMatch(line string) []string {
	m := grepHitLine.FindStringSubmatch(line)
	if m == nil {
		m = grepPathHit.FindStringSubmatch(line)
	}
	if m != nil && logStamp.MatchString(m[1]) {
		return nil
	}
	return m
}

func commonDirPrefix(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	prefix := path.Dir(paths[0])
	if prefix == "." || prefix == "/" {
		return ""
	}
	prefix += "/"
	distinct := map[string]struct{}{paths[0]: {}}
	for _, p := range paths[1:] {
		distinct[p] = struct{}{}
		for prefix != "" && !strings.HasPrefix(p, prefix) {
			trimmed := strings.TrimSuffix(prefix, "/")
			idx := strings.LastIndexByte(trimmed, '/')
			if idx <= 0 {
				prefix = ""
				break
			}
			prefix = trimmed[:idx+1]
		}
		if prefix == "" {
			return ""
		}
	}
	if len(prefix) >= 16 || (len(prefix) >= 12 && len(distinct) >= 2) {
		return prefix
	}
	return ""
}

func foldSearch(original, id, recoverCmd string) string {
	lines := strings.Split(strings.TrimSuffix(original, "\n"), "\n")
	if len(lines) < 12 {
		return original
	}
	// 1. Try Grep/rg <path>:<line>:<content> or <path>:<content> grouping.
	type grepEntry struct {
		path string
		rest string
	}
	var entries []grepEntry
	var matchedPaths []string
	allGrep := true
	for _, line := range lines {
		if line == "" {
			continue
		}
		m := grepMatch(line)
		if m == nil {
			allGrep = false
			break
		}
		entries = append(entries, grepEntry{path: m[1], rest: m[2]})
		matchedPaths = append(matchedPaths, m[1])
	}
	if allGrep && len(entries) >= 12 {
		prefix := commonDirPrefix(matchedPaths)
		var grepOut strings.Builder
		if prefix != "" {
			fmt.Fprintf(&grepOut, "# root: %s\n", prefix)
		}
		lastPath := ""
		for _, e := range entries {
			if e.path != lastPath {
				rel := strings.TrimPrefix(e.path, prefix)
				if rel == "" {
					rel = e.path
				}
				fmt.Fprintf(&grepOut, "## %s\n", rel)
				lastPath = e.path
			}
			grepOut.WriteString(e.rest)
			grepOut.WriteByte('\n')
		}
		header := fmt.Sprintf("[hypercompact: grouped %d grep hits by file; recover: %s %s]\n", len(entries), recoverCmd, id)
		cand := header + grepOut.String()
		if len(cand) < len(original) {
			return cand
		}
	}

	// 2. Try Glob / find / fd file list grouping by parent directory.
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
		dir := path.Dir(line)
		base := path.Base(line)
		if _, exists := byDir[dir]; !exists {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], base)
		validPaths++
	}
	if validPaths >= 12 && len(dirs) < validPaths {
		prefix := commonDirPrefix(lines)
		var b strings.Builder
		fmt.Fprintf(&b, "[hypercompact: grouped %d paths across %d directories; recover: %s %s]\n", validPaths, len(dirs), recoverCmd, id)
		if prefix != "" {
			fmt.Fprintf(&b, "# root: %s\n", prefix)
		}
		for _, dir := range dirs {
			relDir := strings.TrimPrefix(dir+"/", prefix)
			relDir = strings.TrimSuffix(relDir, "/")
			if relDir == "" {
				relDir = "."
			}
			files := byDir[dir]
			canJoin := len(files) > 1
			for _, f := range files {
				if strings.Contains(f, ", ") {
					canJoin = false
					break
				}
			}
			if canJoin {
				fmt.Fprintf(&b, "%s/: %s\n", relDir, strings.Join(files, ", "))
			} else {
				fmt.Fprintf(&b, "%s/:\n", relDir)
				for _, f := range files {
					fmt.Fprintf(&b, "  %s\n", f)
				}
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

func stripCRProgress(line string) string {
	if !strings.ContainsRune(line, '\r') || strings.HasSuffix(line, "\r\n") || hasDiagnostic(line) {
		return line
	}
	parts := strings.Split(strings.TrimSuffix(line, "\n"), "\r")
	for i := len(parts) - 1; i >= 0; i-- {
		if strings.TrimSpace(parts[i]) != "" {
			return parts[i] + "\n"
		}
	}
	return "\n"
}

func isHexByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func lineTemplate(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	inSpace := false
	for i := 0; i < len(line); {
		c := line[i]
		if c == ' ' || c == '\t' {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			i++
			continue
		}
		inSpace = false
		if c == '0' && i+2 < len(line) && (line[i+1] == 'x' || line[i+1] == 'X') && isHexByte(line[i+2]) {
			i += 2
			for i < len(line) && isHexByte(line[i]) {
				i++
			}
			b.WriteByte('#')
			continue
		}
		if isHexByte(c) {
			j := i
			hasAlpha := false
			for j < len(line) && (isHexByte(line[j]) || line[j] == '-') {
				if (line[j] >= 'a' && line[j] <= 'f') || (line[j] >= 'A' && line[j] <= 'F') {
					hasAlpha = true
				}
				j++
			}
			if j-i >= 8 && hasAlpha {
				b.WriteByte('#')
				i = j
				continue
			}
		}
		if c >= '0' && c <= '9' {
			for i < len(line) && line[i] >= '0' && line[i] <= '9' {
				i++
			}
			b.WriteByte('#')
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

var (
	stampTok = regexp.MustCompile(`^(?:\d{4}-\d\d-\d\d|\d{1,2}:\d\d)`)
	hasAlpha = regexp.MustCompile(`[A-Za-z]`)
	pidTok   = regexp.MustCompile(`^\d{4,7}$`)
	// noiseTok matches high-cardinality tokens (hex addresses, long hex ids,
	// hashes, uuids) that differ on nearly every line and are not worth listing.
	noiseTok = regexp.MustCompile(`(?i)0x[0-9a-f]+|(?:^|[=:])[0-9a-f]{8,}$|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

// uniqueKeyLines lists, per omitted line, the identifier-like tokens (file
// names, pod names, PIDs, hashes) that occur in no other line of the run, so a
// similar-line collapse does not erase them. Timestamps, short counters and
// hex/hash/uuid noise tokens are not listed, and neither is anything on a line
// that passed marks as a passed test's. If the list would cost more than half of the omitted bytes
// it is dropped and the lines stay recoverable only through the pointer.
//
// unlisted is how much longer the list would be with those lines in it.
func uniqueKeyLines(omitted []string, passed []uint8, head, tail []string) (list string, unlisted int) {
	count := map[string]int{}
	fields := make([][]string, len(omitted))
	omittedBytes := 0
	for i, l := range omitted {
		omittedBytes += len(l)
		fields[i] = strings.Fields(l)
		seen := map[string]bool{}
		for _, f := range fields[i] {
			if !seen[f] {
				seen[f] = true
				count[f]++
			}
		}
	}
	for _, ls := range [][]string{head, tail} {
		for _, l := range ls {
			for _, f := range strings.Fields(l) {
				count[f] += 2 // visible already; never list as a unique key
			}
		}
	}
	var out strings.Builder
	all := 0
	for i, fs := range fields {
		var keys []string
		for _, f := range fs {
			if count[f] == 1 && !stampTok.MatchString(f) && !noiseTok.MatchString(f) && (hasAlpha.MatchString(f) || pidTok.MatchString(f)) {
				keys = append(keys, f)
			}
		}
		if len(keys) > 0 {
			line := "~ " + strings.Join(keys, " ") + "\n"
			all += len(line)
			if passed[i] == unmarked {
				out.WriteString(line)
			}
		}
	}
	if all*2 > omittedBytes {
		all = 0
	}
	if list = out.String(); len(list)*2 > omittedBytes {
		list = ""
	}
	return list, all - len(list)
}

// foldGeneric never returns a changed view without a recover pointer: blank/CR
// collapses that carry none get one appended, and the original wins if that is
// not smaller.
func foldGeneric(original, id, recoverCmd string) string {
	view := foldGenericRaw(original, id, recoverCmd)
	if view == original || strings.Contains(view, "recover: "+recoverCmd+" "+id) {
		return view
	}
	view += fmt.Sprintf("[hypercompact: collapsed blank/progress lines; recover: %s %s]\n", recoverCmd, id)
	if len(view) >= len(original) {
		return original
	}
	return view
}

// protectedRow matches ps state rows (Z/D/T/X) and unhealthy kubectl pod
// statuses that must stay verbatim wherever the generic fold runs.
var protectedRow = regexp.MustCompile(`^\S+\s+\d+\s+\d+(?:\.\d+)?\s+\d+(?:\.\d+)?\s+\d+\s+\d+\s+\S+\s+[ZDTX]\S*\s|\s(?:CrashLoopBackOff|Error|Evicted|ImagePullBackOff|ErrImagePull|OOMKilled|CreateContainerConfigError)\s`)

func foldGenericRaw(original, id, recoverCmd string) string {
	lines := strings.SplitAfter(original, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) < 12 {
		return original
	}

	// Pass 1: collapse CR progress frames, excess blank lines, identical runs, and template-similar runs.
	p1Changed := false
	cleaned := make([]string, len(lines))
	tmpl := make([]string, len(lines))
	diag := make([]bool, len(lines))
	for i, l := range lines {
		cl := stripCRProgress(l)
		if cl != l {
			p1Changed = true
		}
		cleaned[i] = cl
		diag[i] = hasDiagnostic(cl) || compilerLoc.MatchString(cl) || protectedRow.MatchString(cl)
		tmpl[i] = lineTemplate(cl)
	}
	// Failed tests' lines are kept as they are, without the diagnostic context.
	context := slices.Clone(diag)
	markFailedBlocks(cleaned, diag)
	// pass1 collapses similar lines. With blocks, neighbouring passed lines of a
	// failing test run go first, without the first and last one staying.
	passed := passedLines(cleaned)
	hasBlocks := slices.Contains(passed, wholePassed)
	pass1 := func(blocks bool) (string, int) {
		var p1 strings.Builder
		blanks := 0
		unnamed := 0 // bytes of passed names left out of the lists
		left := func(i int) bool { return blocks && passed[i] == wholePassed }
		for i := 0; i < len(cleaned); {
			if strings.TrimSpace(cleaned[i]) == "" {
				blanks++
				if blanks <= 1 {
					p1.WriteString(cleaned[i])
				} else {
					p1Changed = true
				}
				i++
				continue
			}
			blanks = 0

			if left(i) {
				end, marker := passedBlock(cleaned, passed, i, id, recoverCmd)
				if marker != "" {
					p1Changed = true
					p1.WriteString(marker)
				} else {
					p1.WriteString(strings.Join(cleaned[i:end], ""))
				}
				i = end
				continue
			}

			if !diag[i] {
				j := i + 1
				for j < len(cleaned) && !diag[j] && !left(j) && cleaned[j] == cleaned[i] {
					j++
				}
				if j-i >= 4 {
					p1Changed = true
					p1.WriteString(cleaned[i])
					fmt.Fprintf(&p1, "[hypercompact: omitted %d repeated lines, original lines %d-%d; recover: %s %s --lines %d:%d]\n",
						j-i-2, i+2, j-1, recoverCmd, id, i+2, j-1)
					p1.WriteString(cleaned[j-1])
					i = j
					continue
				}

				k := i + 1
				for k < len(cleaned) && !diag[k] && !left(k) && strings.TrimSpace(cleaned[k]) != "" && tmpl[k] == tmpl[i] {
					k++
				}
				if k-i >= 8 {
					p1Changed = true
					p1.WriteString(cleaned[i])
					p1.WriteString(cleaned[i+1])
					fmt.Fprintf(&p1, "[hypercompact: omitted %d similar lines, original lines %d-%d; recover: %s %s --lines %d:%d]\n",
						k-i-4, i+3, k-2, recoverCmd, id, i+3, k-2)
					list, more := uniqueKeyLines(cleaned[i+2:k-2], passed[i+2:k-2], cleaned[i:i+2], cleaned[k-2:k])
					p1.WriteString(list)
					unnamed += more
					p1.WriteString(cleaned[k-2])
					p1.WriteString(cleaned[k-1])
					i = k
					continue
				}
			}

			p1.WriteString(cleaned[i])
			i++
		}
		return p1.String(), unnamed
	}

	// size is what best would take with passed names listed. It decides between
	// the passes, so that leaving the names out changes nothing else.
	best, size := original, len(original)
	p1, unnamed := pass1(false)
	if p1Changed && len(p1) < len(best) {
		best, size = p1, len(p1)+unnamed
	}
	if hasBlocks {
		if view, _ := pass1(true); len(view) < len(best) {
			best = view
		}
		// The second pass keeps no passed line for the sake of its name.
		for i := range lines {
			if passed[i] == wholePassed {
				diag[i], context[i] = false, false
			}
		}
	}
	if blk := foldDiagBlocks(original, id, recoverCmd); len(blk) < size {
		best, size = blk, len(blk)
	}
	if strings.Contains(best, "recover: ") && smallEnough(original, size) {
		return best
	}

	// Pass 2: head + diagnostics + tail for massive unstructured outputs.
	if len(original) >= 12288 && len(lines) >= 140 {
		keep := make([]bool, len(lines))
		for i := 0; i < 40 && i < len(lines); i++ {
			keep[i] = true
		}
		for i := len(lines) - 40; i < len(lines); i++ {
			if i >= 0 {
				keep[i] = true
			}
		}
		for i := 0; i < len(lines); i++ {
			keep[i] = keep[i] || diag[i]
			if context[i] {
				if i > 0 {
					keep[i-1] = keep[i-1] || passed[i-1] != wholePassed
				}
				if i+1 < len(lines) {
					keep[i+1] = keep[i+1] || passed[i+1] != wholePassed
				}
			}
		}

		var p2 strings.Builder
		for i := 0; i < len(lines); {
			if keep[i] {
				p2.WriteString(cleaned[i])
				i++
				continue
			}
			j := i + 1
			for j < len(lines) && !keep[j] {
				j++
			}
			if j-i >= 6 {
				fmt.Fprintf(&p2, "[hypercompact: omitted %d lines (original lines %d-%d); recover: %s %s --lines %d:%d]\n",
					j-i, i+1, j, recoverCmd, id, i+1, j)
			} else {
				// Passed lines can be worth a marker in fewer lines.
				for k := i; k < j; {
					end, marker := passedBlock(cleaned[:j], passed, k, id, recoverCmd)
					if marker == "" {
						end = max(end, k+1)
						marker = strings.Join(cleaned[k:end], "")
					}
					p2.WriteString(marker)
					k = end
				}
			}
			i = j
		}
		if p2.Len() < min(size, len(original)) {
			best = p2.String()
		}
	}
	return best
}

func isPassingTestLine(line string) bool {
	if pytestLine.MatchString(line) || cargoPassLine.MatchString(line) {
		return true
	}
	if hasDiagnostic(line) {
		return false
	}
	return jsTestLine.MatchString(line) ||
		isBenignProgressLine(line)
}

func goTestPairEnd(lines []string, start int) int {
	i := start
	for i+1 < len(lines) {
		mRun := goRunLine.FindStringSubmatch(lines[i])
		mPass := goPassLine.FindStringSubmatch(lines[i+1])
		if mRun == nil || mPass == nil || mRun[1] != mPass[1] {
			// The exact RUN/PASS forms prove the status; words in the test
			// name (TestErrorPath, TestFailover) are not diagnostics.
			break
		}
		i += 2
	}
	return i
}

func foldFailingTests(original, id, recoverCmd string) string {
	lines := strings.SplitAfter(original, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	// Which view is chosen is decided without leaving passed blocks out, so
	// that only passed lines go.
	passed := passedLines(lines)
	view := failingRunView(lines, make([]uint8, len(lines)), id, recoverCmd)
	short := view
	if slices.Contains(passed, wholePassed) {
		short = failingRunView(lines, passed, id, recoverCmd)
	}
	if compactEnough(original, view) {
		return short
	}
	// A non-zero exit is routed here for every command, not only test runs, so
	// fall back to the general fold. It keeps every diagnostic line verbatim.
	other := original
	if cand := foldDiagnostics(original, id, recoverCmd); compactEnough(original, cand) {
		other = cand
	} else if cand := foldGeneric(original, id, recoverCmd); compactEnough(original, cand) {
		other = cand
	}
	if compactEnough(original, short) && len(short) <= len(other) {
		return short
	}
	return other
}

// failingRunView leaves out the blocks that passed marks, and keeps the first
// and last line of other runs of passing lines.
func failingRunView(lines []string, passed []uint8, id, recoverCmd string) string {
	var b strings.Builder
	next := 0 // the first wholly passed line at or after i
	for i := 0; i < len(lines); {
		if passed[i] == wholePassed {
			end, marker := passedBlock(lines, passed, i, id, recoverCmd)
			if marker == "" {
				marker = strings.Join(lines[i:end], "")
			}
			b.WriteString(marker)
			i = end
			continue
		}
		if next <= i {
			if next = slices.Index(passed[i:], wholePassed) + i; next < i {
				next = len(lines)
			}
		}
		if end := goTestPairEnd(lines[:next], i); end-i >= 8 {
			b.WriteString(lines[i])
			b.WriteString(lines[i+1])
			fmt.Fprintf(&b, "[hypercompact: omitted %d passing test lines (original lines %d-%d); recover: %s %s --lines %d:%d]\n",
				end-i-4, i+3, end-2, recoverCmd, id, i+3, end-2)
			b.WriteString(lines[end-2])
			b.WriteString(lines[end-1])
			i = end
			continue
		}
		if isPassingTestLine(lines[i]) {
			j := i + 1
			for j < next && isPassingTestLine(lines[j]) {
				j++
			}
			if j-i >= 4 {
				b.WriteString(lines[i])
				fmt.Fprintf(&b, "[hypercompact: omitted %d passing test lines (original lines %d-%d); recover: %s %s --lines %d:%d]\n",
					j-i-2, i+2, j-1, recoverCmd, id, i+2, j-1)
				b.WriteString(lines[j-1])
				i = j
				continue
			}
		}
		b.WriteString(lines[i])
		i++
	}
	return b.String()
}
