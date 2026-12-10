package compact

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Detector-gated fold for three tabular command outputs: `ls -l`, `ps aux` and
// `kubectl get pods`. Rows that look unhealthy or unusual stay verbatim; the
// rest collapse to per-class counts (plus identifiers where cheap). Any
// mismatch or doubt in the shape returns ok=false so the generic fold runs
// unchanged. The original stays recoverable byte-exact via the pointer.

const (
	listingRowCap   = 400  // max bytes of one verbatim anomaly row
	listingCPUHigh  = 20.0 // ps %CPU at or above this is an anomaly
	listingMemHigh  = 5.0  // ps %MEM at or above this is an anomaly
	listingCmdLong  = 100  // ps commands longer than this are anomalies
	listingBigFloor = 1 << 20
	listingMinLs    = 12
	listingMaxParts = 40 // max listed ranges/values per name pattern; the rest is counted
)

var (
	kcHeaderRe   = regexp.MustCompile(`^(NAMESPACE +)?NAME +READY +STATUS +RESTARTS +AGE *$`)
	psHeaderRe   = regexp.MustCompile(`^USER +PID +%CPU +%MEM +VSZ +RSS +TTY +STAT +START +TIME +COMMAND *$`)
	lsRowRe      = regexp.MustCompile(`^([-dlpsb])([-rwxsStT]{9})[.+@]? +\d+ +(\S+) +(\S+) +(\d+) +[A-Z][a-z]{2} +\d{1,2} +(?:\d{2}:\d{2}|\d{4}) (.+)$`)
	lsTotalRe    = regexp.MustCompile(`^total \d+$`)
	kcReadyRe    = regexp.MustCompile(`^(\d+)/(\d+)$`)
	kcStatusRe   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9:/_-]*$`)
	kcRSNameRe   = regexp.MustCompile(`-[0-9a-f]{8,10}-[a-z0-9]{5}$`)
	kcLooseRe    = regexp.MustCompile(`-[0-9a-f]{5,10}(?:-[a-z0-9]{3,6})?$`)
	kcOrdinalRe  = regexp.MustCompile(`-\d+$`)
	psStatRe     = regexp.MustCompile(`^[A-Za-z<][A-Za-z0-9<+]*$`)
	digitRunRe   = regexp.MustCompile(`\d+`)
	hexNoiseRe   = regexp.MustCompile(`[0-9a-f]{8,}`)
	hexLetterRe  = regexp.MustCompile(`[a-f]`)
	allDigitsRe  = regexp.MustCompile(`^\d+$`)
	listingNoPtn = "{}\r"
)

// foldListing returns the grouped view when original is a strict ls -l, ps aux
// or kubectl get pods table and the view is clearly smaller.
func foldListing(original, id, recoverCmd string) (string, bool) {
	if strings.ContainsAny(original, listingNoPtn) || !utf8.ValidString(original) {
		return "", false
	}
	lines := strings.Split(strings.TrimSuffix(original, "\n"), "\n")
	if len(lines) < 3 {
		return "", false
	}
	var hdr, anom []string
	var groups []listingGroup
	var normal int
	var ok bool
	switch {
	case kcHeaderRe.MatchString(lines[0]):
		hdr, anom, groups, normal, ok = parseKubectl(lines)
	case psHeaderRe.MatchString(lines[0]):
		hdr, anom, groups, normal, ok = parsePS(lines)
	default:
		hdr, anom, groups, normal, ok = parseLs(lines)
	}
	if !ok {
		return "", false
	}
	var b strings.Builder
	for _, l := range hdr {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	for _, l := range anom {
		b.WriteString(capRow(l))
		b.WriteByte('\n')
	}
	for _, g := range groups {
		fmt.Fprintf(&b, "# %s (%d): %s\n", g.key, g.n, g.body)
	}
	fmt.Fprintf(&b, "[hypercompact: %d normal rows grouped, %d anomalies kept verbatim; recover: %s %s]\n", normal, len(anom), recoverCmd, id)
	view := b.String()
	if !compactEnough(original, view) {
		return "", false
	}
	return view, true
}

type listingGroup struct {
	key  string
	n    int
	body string
}

func capRow(l string) string {
	if len(l) <= listingRowCap {
		return l
	}
	return strings.ToValidUTF8(l[:listingRowCap], "") + " [...]"
}

// ---- ls -l ----

type lsRow struct {
	raw, perm, owner, name string
	size                   int64
}

func parseLs(lines []string) (hdr, anom []string, groups []listingGroup, normal int, ok bool) {
	if lsTotalRe.MatchString(lines[0]) {
		hdr = lines[:1]
		lines = lines[1:]
	}
	if len(lines) < listingMinLs {
		return
	}
	rows := make([]lsRow, 0, len(lines))
	for _, l := range lines {
		m := lsRowRe.FindStringSubmatch(l)
		if m == nil {
			return
		}
		size, err := strconv.ParseInt(m[5], 10, 64)
		if err != nil {
			return
		}
		name, _, _ := strings.Cut(m[6], " -> ")
		rows = append(rows, lsRow{raw: l, perm: m[1] + m[2], owner: m[3] + ":" + m[4], name: name, size: size})
	}
	var sizes []int64
	permCount, ownCount := map[string]int{}, map[string]int{}
	for _, r := range rows {
		ownCount[r.owner]++
		if r.perm[0] == '-' {
			sizes = append(sizes, r.size)
			permCount[r.perm]++
		}
	}
	bigAt := int64(listingBigFloor)
	if len(sizes) > 0 {
		sort.Slice(sizes, func(i, j int) bool { return sizes[i] < sizes[j] })
		if m := 20 * sizes[len(sizes)/2]; m > bigAt {
			bigAt = m
		}
	}
	modalPerm, modalOwn := modal(permCount), modal(ownCount)
	byClass := map[string][]string{}
	for _, r := range rows {
		p := r.perm
		isAnom := p[0] == 'l' || strings.ContainsAny(p, "sStT") || (p[8] == 'w' && p[0] != 'l') ||
			(p[0] == '-' && (r.size >= bigAt || p != modalPerm)) || r.owner != modalOwn
		if isAnom {
			anom = append(anom, r.raw)
			continue
		}
		cls := "file"
		switch {
		case p[0] == 'd' && p[4:] == "------":
			cls = "private-dir"
		case strings.HasPrefix(r.name, "."):
			cls = "hidden"
		case p[0] == 'd':
			cls = "dir"
		}
		byClass[cls] = append(byClass[cls], r.name)
		normal++
	}
	for _, cls := range []string{"dir", "private-dir", "hidden", "file"} {
		if names := byClass[cls]; len(names) > 0 {
			groups = append(groups, listingGroup{cls, len(names), compressNames(names)})
		}
	}
	ok = true
	return
}

// isHashName reports a name with an 8+ hex run that contains a letter; pure
// digit runs (dates such as backup_20240101.tar) are listed, not counted.
func isHashName(n string) bool {
	for _, m := range hexNoiseRe.FindAllString(n, -1) {
		if hexLetterRe.MatchString(m) {
			return true
		}
	}
	return false
}

func modal(m map[string]int) string {
	best, bn := "", 0
	for k, n := range m {
		if n > bn || (n == bn && k < best) {
			best, bn = k, n
		}
	}
	return best
}

// compressNames renders names as prefix{lo..hi,...}suffix groups over the last
// digit run (a..b or a..b/step ranges, so the expansion equals the input set), counts
// hash-like names as `template xN` and lists the rest verbatim.
func compressNames(names []string) string {
	type key struct {
		pre, suf string
		w        int
	}
	var order []key
	nums := map[key][]int{}
	hashed := map[string]int{}
	var hashOrder, raw []string
	for _, n := range names {
		if isHashName(n) {
			t := hexNoiseRe.ReplaceAllStringFunc(n, func(m string) string {
				if hexLetterRe.MatchString(m) {
					return "<hex>"
				}
				return m
			})
			if hashed[t] == 0 {
				hashOrder = append(hashOrder, t)
			}
			hashed[t]++
			continue
		}
		loc := digitRunRe.FindAllStringIndex(n, -1)
		if len(loc) == 0 || loc[len(loc)-1][1]-loc[len(loc)-1][0] > 18 {
			raw = append(raw, n)
			continue
		}
		l := loc[len(loc)-1]
		k := key{n[:l[0]], n[l[1]:], l[1] - l[0]}
		v, _ := strconv.Atoi(n[l[0]:l[1]])
		if _, seen := nums[k]; !seen {
			order = append(order, k)
		}
		nums[k] = append(nums[k], v)
	}
	var out []string
	for _, k := range order {
		ns := nums[k]
		if len(ns) < 3 {
			for _, v := range ns {
				raw = append(raw, fmt.Sprintf("%s%0*d%s", k.pre, k.w, v, k.suf))
			}
			continue
		}
		sort.Ints(ns)
		var parts []string
		for i := 0; i < len(ns); {
			j, step := i, 1
			if i+1 < len(ns) && ns[i+1] > ns[i] {
				step = ns[i+1] - ns[i]
				for j = i + 1; j+1 < len(ns) && ns[j+1]-ns[j] == step; j++ {
				}
			}
			switch {
			case j-i < 2: // fewer than 3 evenly spaced values: emit one
				parts = append(parts, fmt.Sprintf("%0*d", k.w, ns[i]))
				i++
				continue
			case step == 1:
				parts = append(parts, fmt.Sprintf("%0*d..%0*d", k.w, ns[i], k.w, ns[j]))
			default:
				parts = append(parts, fmt.Sprintf("%0*d..%0*d/%d", k.w, ns[i], k.w, ns[j], step))
			}
			i = j + 1
		}
		if len(parts) > listingMaxParts {
			parts = append(parts[:listingMaxParts], fmt.Sprintf("+%d more", len(parts)-listingMaxParts))
		}
		out = append(out, fmt.Sprintf("%s{%s}%s", k.pre, strings.Join(parts, ","), k.suf))
	}
	out = append(out, raw...)
	for _, t := range hashOrder {
		out = append(out, fmt.Sprintf("%s x%d", t, hashed[t]))
	}
	return strings.Join(out, " ")
}

// ---- ps aux ----

type psRow struct {
	raw, user, pid, cmd string
	anom                bool
}

func parsePS(lines []string) (hdr, anom []string, groups []listingGroup, normal int, ok bool) {
	hdr = lines[:1]
	var rows []psRow
	for _, l := range lines[1:] {
		f := fieldsN(l, 11)
		if len(f) != 11 || strings.HasPrefix(f[0], "[") || !allDigitsRe.MatchString(f[1]) || !psStatRe.MatchString(f[7]) {
			return
		}
		cpu, e1 := strconv.ParseFloat(f[2], 64)
		mem, e2 := strconv.ParseFloat(f[3], 64)
		if e1 != nil || e2 != nil {
			return
		}
		rows = append(rows, psRow{raw: l, user: f[0], pid: f[1], cmd: f[10],
			anom: strings.ContainsAny(f[7], "ZDTX") || cpu >= listingCPUHigh || mem >= listingMemHigh || len(f[10]) > listingCmdLong})
	}
	if len(rows) == 0 {
		return
	}
	// Class = user + full command, digits intact (no truncation, no argument cut,
	// no normalisation), so a differing user, path or argument never hides in a
	// bulk group. Classes of <= 3 rows print each row's command verbatim; larger
	// classes print their command once (capped) with the PID list. Every distinct
	// command therefore appears in the view; if that is not compact enough,
	// foldListing returns ok=false and the generic fold runs unchanged.
	cls := make([]string, len(rows))
	size := map[string]int{}
	for i, r := range rows {
		if !r.anom {
			normal++
			cls[i] = r.user + " " + r.cmd
			size[cls[i]]++
		}
	}
	type gk struct {
		small bool
		key   string
	}
	var keys []gk
	byKey := map[gk][]string{}
	for i, r := range rows {
		var k gk
		var v string
		switch {
		case r.anom:
			anom = append(anom, r.raw)
			continue
		case size[cls[i]] <= 3:
			k, v = gk{true, "[" + r.user + ": few-row commands]"}, capRow(r.pid+" "+r.cmd)
		default:
			k, v = gk{false, capRow(cls[i])}, r.pid
		}
		if _, seen := byKey[k]; !seen {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], v)
	}
	for _, k := range keys {
		if k.small {
			groups = append(groups, listingGroup{k.key, len(byKey[k]), strings.Join(byKey[k], "; ")})
		} else {
			groups = append(groups, listingGroup{k.key, len(byKey[k]), "PIDs " + strings.Join(byKey[k], " ")})
		}
	}
	ok = true
	return
}

// fieldsN splits on runs of spaces into at most n fields; the last keeps the
// remainder verbatim (minus leading spaces).
func fieldsN(s string, n int) []string {
	var out []string
	for len(out) < n-1 {
		s = strings.TrimLeft(s, " ")
		if s == "" {
			return out
		}
		i := strings.IndexByte(s, ' ')
		if i < 0 {
			return append(out, s)
		}
		out = append(out, s[:i])
		s = s[i:]
	}
	if s = strings.TrimLeft(s, " "); s != "" {
		out = append(out, s)
	}
	return out
}

// ---- kubectl get pods ----

func parseKubectl(lines []string) (hdr, anom []string, groups []listingGroup, normal int, ok bool) {
	hdr = lines[:1]
	allNS := strings.HasPrefix(lines[0], "NAMESPACE")
	type kcRow struct{ ns, name, status, ready string }
	var norm []kcRow
	for _, l := range lines[1:] {
		f := strings.Fields(l)
		ns := "-"
		if allNS {
			if len(f) < 6 {
				return
			}
			ns, f = f[0], f[1:]
		}
		// name ready status restarts [(Xm ago)] age
		if len(f) < 5 || (len(f) > 5 && (!strings.HasPrefix(f[4], "(") || !strings.HasSuffix(f[len(f)-2], ")"))) {
			return
		}
		m := kcReadyRe.FindStringSubmatch(f[1])
		restarts, err := strconv.Atoi(f[3])
		if m == nil || err != nil || !kcStatusRe.MatchString(f[2]) {
			return
		}
		// Completed gets its own class (never counted as Running); only
		// non-Running/Completed, not-ready Running or restarted pods are anomalies.
		if (f[2] != "Running" && f[2] != "Completed") || (f[2] == "Running" && m[1] != m[2]) || restarts > 0 {
			anom = append(anom, l)
			continue
		}
		norm = append(norm, kcRow{ns, f[0], f[2], f[1]})
	}
	normal = len(norm)
	var keys []string
	count := map[string]int{}
	add := func(dep func(kcRow) string) {
		keys, count = nil, map[string]int{}
		for _, r := range norm {
			k := r.ns + "/" + dep(r) + " " + r.status + " " + r.ready
			if count[k] == 0 {
				keys = append(keys, k)
			}
			count[k]++
		}
	}
	add(func(r kcRow) string { return podClass(r.name) })
	if len(keys)*5 > normal { // heuristic class derivation failed: group by namespace and status only
		add(func(kcRow) string { return "*" })
	}
	for _, k := range keys {
		groups = append(groups, listingGroup{k, count[k], "pods restarts=0"})
	}
	ok = true
	return
}

func podClass(name string) string {
	for _, re := range []*regexp.Regexp{kcRSNameRe, kcLooseRe, kcOrdinalRe} {
		if loc := re.FindStringIndex(name); loc != nil && loc[0] > 0 {
			return name[:loc[0]]
		}
	}
	return name
}
