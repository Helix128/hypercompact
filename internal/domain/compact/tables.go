package compact

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// TableSchemaV1 is the versioned kind for schema+rows table factoring.
const TableSchemaV1 = "codec/v1/table-schema"

var (
	markdownSepCell = regexp.MustCompile(`^:?-{2,}:?$`)
	alignedColSplit = regexp.MustCompile(`\s{2,}`)
)

func tableSchemaView(original, pointer string) (string, bool) {
	if !utf8.ValidString(original) || strings.TrimSpace(original) == "" {
		return "", false
	}
	if view, ok := jsonArrayTableView(original, pointer); ok {
		return view, true
	}
	if view, ok := markdownTableView(original, pointer); ok {
		return view, true
	}
	if view, ok := delimitedTableView(original, pointer); ok {
		return view, true
	}
	return "", false
}

func jsonArrayTableView(original, pointer string) (string, bool) {
	trimmed := strings.TrimSpace(original)
	if len(trimmed) == 0 || (trimmed[0] != '[' && trimmed[0] != '{') {
		return "", false
	}
	val, err := strictJSONDecode([]byte(original))
	if err != nil {
		return "", false
	}
	var rows []any
	var headerPrefix strings.Builder
	switch v := val.(type) {
	case []any:
		rows = v
	case map[string]any:
		if len(v) > 4 {
			return "", false
		}
		var arrayKey string
		for k, mv := range v {
			if arr, ok := mv.([]any); ok && len(arr) >= 4 {
				if arrayKey != "" {
					return "", false
				}
				arrayKey = k
				rows = arr
			}
		}
		if arrayKey == "" {
			return "", false
		}
		keys := make([]string, 0, len(v)-1)
		for k := range v {
			if k != arrayKey {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			enc, err := json.Marshal(v[k])
			if err != nil {
				return "", false
			}
			fmt.Fprintf(&headerPrefix, "# %s: %s\n", k, enc)
		}
		fmt.Fprintf(&headerPrefix, "# rows: %s (%d)\n", arrayKey, len(rows))
	default:
		return "", false
	}

	if len(rows) < 4 {
		return "", false
	}
	keySet := make(map[string]struct{})
	for _, r := range rows {
		obj, ok := r.(map[string]any)
		if !ok || len(obj) == 0 {
			return "", false
		}
		for k := range obj {
			if strings.ContainsAny(k, "\t\r\n") {
				return "", false
			}
			keySet[k] = struct{}{}
			if len(keySet) > 20 {
				return "", false
			}
		}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	b.WriteString(headerPrefix.String())
	if headerPrefix.Len() == 0 {
		fmt.Fprintf(&b, "# table-schema (%d rows)\n", len(rows))
	}
	b.WriteString(strings.Join(keys, "\t"))
	b.WriteByte('\n')
	for _, r := range rows {
		obj := r.(map[string]any)
		for idx, k := range keys {
			val, exists := obj[k]
			var cell string
			if !exists {
				cell = ""
			} else {
				var ok bool
				cell, ok = formatScalarCell(val)
				if !ok {
					return "", false
				}
			}
			if idx > 0 {
				b.WriteByte('\t')
			}
			b.WriteString(cell)
		}
		b.WriteByte('\n')
	}
	out := strings.TrimSuffix(b.String(), "\n") + pointer
	if len(out) >= len(original) {
		return "", false
	}
	return out, true
}

func formatScalarCell(val any) (string, bool) {
	switch v := val.(type) {
	case nil:
		return "null", true
	case bool:
		if v {
			return "true", true
		}
		return "false", true
	case json.Number:
		return v.String(), true
	case string:
		if strings.ContainsAny(v, "\t\r\n") {
			return "", false
		}
		return v, true
	default:
		return "", false
	}
}

func markdownTableView(original, pointer string) (string, bool) {
	lines := strings.Split(strings.TrimSuffix(original, "\n"), "\n")
	if len(lines) < 6 {
		return "", false
	}
	header, ok := splitPipeRow(lines[0])
	if !ok || len(header) < 2 {
		return "", false
	}
	sep, ok := splitPipeRow(lines[1])
	if !ok || len(sep) != len(header) {
		return "", false
	}
	for _, cell := range sep {
		if !markdownSepCell.MatchString(cell) {
			return "", false
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# table-schema (%d rows)\n", len(lines)-2)
	b.WriteString(strings.Join(header, " | "))
	b.WriteByte('\n')
	for _, line := range lines[2:] {
		row, ok := splitPipeRow(line)
		if !ok || len(row) != len(header) {
			return "", false
		}
		b.WriteString(strings.Join(row, " | "))
		b.WriteByte('\n')
	}
	out := strings.TrimSuffix(b.String(), "\n") + pointer
	if len(out) >= len(original) {
		return "", false
	}
	return out, true
}

func splitPipeRow(line string) ([]string, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "|") || !strings.HasSuffix(trimmed, "|") || len(trimmed) < 2 {
		return nil, false
	}
	inner := trimmed[1 : len(trimmed)-1]
	parts := strings.Split(inner, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts, true
}

func delimitedTableView(original, pointer string) (string, bool) {
	lines := strings.Split(strings.TrimSuffix(original, "\n"), "\n")
	if len(lines) < 5 {
		return "", false
	}
	// Try TSV first, then aligned whitespace columns.
	if out, ok := trySplitTable(lines, "\t", "\t", original, pointer); ok {
		return out, true
	}
	return tryAlignedTable(lines, original, pointer)
}

func trySplitTable(lines []string, sep, outSep, original, pointer string) (string, bool) {
	header := strings.Split(lines[0], sep)
	if len(header) < 2 {
		return "", false
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# table-schema (%d rows)\n", len(lines)-1)
	for i := range header {
		header[i] = strings.TrimSpace(header[i])
	}
	b.WriteString(strings.Join(header, outSep))
	b.WriteByte('\n')
	for _, line := range lines[1:] {
		cols := strings.Split(line, sep)
		if len(cols) != len(header) {
			return "", false
		}
		for i := range cols {
			cols[i] = strings.TrimSpace(cols[i])
		}
		b.WriteString(strings.Join(cols, outSep))
		b.WriteByte('\n')
	}
	out := strings.TrimSuffix(b.String(), "\n") + pointer
	if len(out) >= len(original) {
		return "", false
	}
	return out, true
}

func tryAlignedTable(lines []string, original, pointer string) (string, bool) {
	header := splitAlignedColumns(lines[0])
	if len(header) < 2 {
		return "", false
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# table-schema (%d rows)\n", len(lines)-1)
	b.WriteString(strings.Join(header, "\t"))
	b.WriteByte('\n')
	for _, line := range lines[1:] {
		cols := splitAlignedColumns(line)
		if len(cols) != len(header) {
			return "", false
		}
		b.WriteString(strings.Join(cols, "\t"))
		b.WriteByte('\n')
	}
	out := strings.TrimSuffix(b.String(), "\n") + pointer
	if len(out) >= len(original) {
		return "", false
	}
	return out, true
}

func splitAlignedColumns(line string) []string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil
	}
	return alignedColSplit.Split(trimmed, -1)
}
