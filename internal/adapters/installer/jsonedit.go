package installer

// A small editor for JSON with comments and trailing commas. It changes a
// document only at the offsets of the member or element it adds or removes, so
// every other byte stays as the user wrote it.

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

type node struct {
	open       byte // '{', '[' or 0 for a scalar
	start, end int
	items      []item
}

type item struct {
	start int // of the key, or of the value in an array
	key   string
	val   *node
	comma int // offset of the comma after the value, or -1
}

// member returns the index of the last member with key, the one decoders keep.
func (n *node) member(key string) int {
	if n != nil && n.open == '{' {
		for i := len(n.items) - 1; i >= 0; i-- {
			if n.items[i].key == key {
				return i
			}
		}
	}
	return -1
}

// lookup follows string keys and int indexes, and returns nil if one is missing.
func (n *node) lookup(path ...any) *node {
	for _, p := range path {
		i, ok := p.(int)
		if key, isKey := p.(string); isKey {
			i, ok = n.member(key), true
		}
		if !ok || n == nil || i < 0 || i >= len(n.items) {
			return nil
		}
		n = n.items[i].val
	}
	return n
}

// blankComments returns a copy of b with every comment turned into spaces.
func blankComments(b []byte) ([]byte, error) {
	out := slices.Clone(b)
	for i := 0; i < len(out); i++ {
		switch {
		case out[i] == '"':
			for i++; i < len(out) && out[i] != '"'; i++ {
				if out[i] == '\\' {
					i++
				}
			}
		case bytes.HasPrefix(out[i:], []byte("//")):
			for ; i < len(out) && out[i] != '\n' && out[i] != '\r'; i++ {
				out[i] = ' '
			}
			i--
		case bytes.HasPrefix(out[i:], []byte("/*")):
			n := bytes.Index(out[i+2:], []byte("*/"))
			if n < 0 {
				return nil, errors.New("unterminated comment")
			}
			for end := i + n + 4; i < end; i++ {
				if out[i] != '\n' && out[i] != '\r' {
					out[i] = ' '
				}
			}
			i--
		}
	}
	return out, nil
}

const bom = "\ufeff"

// parseDoc indexes a document that may hold comments and trailing commas.
func parseDoc(b []byte) (*node, error) {
	src := slices.Clone(b)
	if bytes.HasPrefix(src, []byte(bom)) {
		copy(src, "   ")
	}
	src, err := blankComments(src)
	if err != nil {
		return nil, err
	}
	strict := slices.Clone(src)
	var prev byte
	for i := 0; i < len(strict); i++ {
		c := strict[i]
		switch c {
		case ' ', '\t', '\r', '\n':
			continue
		case '"':
			for i++; i < len(strict) && strict[i] != '"'; i++ {
				if strict[i] == '\\' {
					i++
				}
			}
		case ',':
			next := skipSpace(strict, i+1)
			if next < len(strict) && (strict[next] == '}' || strict[next] == ']') && prev != '{' && prev != '[' && prev != ',' {
				strict[i] = ' '
			}
		}
		prev = c
	}
	var v any
	if err := json.Unmarshal(strict, &v); err != nil {
		return nil, err
	}
	return scan(src, skipSpace(src, 0)), nil
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && strings.IndexByte(" \t\r\n", b[i]) >= 0 {
		i++
	}
	return i
}

// skipSpaceBack returns the start of the run of whitespace that ends at i.
func skipSpaceBack(b []byte, i int) int {
	for i > 0 && strings.IndexByte(" \t\r\n", b[i-1]) >= 0 {
		i--
	}
	return i
}

func stringEnd(b []byte, i int) int {
	for i++; b[i] != '"'; i++ {
		if b[i] == '\\' {
			i++
		}
	}
	return i + 1
}

// scan reads the value at i of a document already known to be valid.
func scan(b []byte, i int) *node {
	n := &node{start: i}
	switch b[i] {
	case '{', '[':
		n.open = b[i]
		for i = skipSpace(b, i+1); b[i] != '}' && b[i] != ']'; {
			it := item{start: i, comma: -1}
			if n.open == '{' {
				end := stringEnd(b, i)
				_ = json.Unmarshal(b[i:end], &it.key)
				i = skipSpace(b, skipSpace(b, end)+1) // past the colon
			}
			it.val = scan(b, i)
			if i = skipSpace(b, it.val.end); b[i] == ',' {
				it.comma = i
				i = skipSpace(b, i+1)
			}
			n.items = append(n.items, it)
		}
		n.end = i + 1
	case '"':
		n.end = stringEnd(b, i)
	default:
		for i < len(b) && strings.IndexByte(" \t\r\n,}]", b[i]) < 0 {
			i++
		}
		n.end = i
	}
	return n
}

func splice(b []byte, from, to int, text string) []byte {
	return slices.Concat(b[:from], []byte(text), b[to:])
}

// sameLineComment returns where the comments that follow i on its line end, or i.
func sameLineComment(b []byte, i int) int {
	last := i
	for p := i; ; {
		for p < len(b) && (b[p] == ' ' || b[p] == '\t') {
			p++
		}
		switch {
		case bytes.HasPrefix(b[p:], []byte("//")):
			end := p
			for end < len(b) && b[end] != '\n' && b[end] != '\r' {
				end++
			}
			return skipSpaceBack(b, end)
		case bytes.HasPrefix(b[p:], []byte("/*")):
			end := p + 4 + bytes.Index(b[p+2:], []byte("*/"))
			if bytes.ContainsAny(b[p:end], "\r\n") {
				return last
			}
			last, p = end, end
		default:
			return last
		}
	}
}

// inLineComment reports whether the byte before i belongs to a // comment.
func inLineComment(b []byte, i int) bool {
	blank, err := blankComments(b)
	return err == nil && i > 0 && blank[i-1] != b[i-1] && !bytes.HasSuffix(b[:i], []byte("*/"))
}

// commentsIn returns the comments of a value or member that is valid JSON.
func commentsIn(b []byte) []string {
	blank, err := blankComments(b)
	if err != nil {
		return nil
	}
	var found []string
	for i := 0; i < len(b); i++ {
		if b[i] != '/' || blank[i] == b[i] {
			continue
		}
		end := i
		if b[i+1] == '*' {
			end = i + 4 + bytes.Index(b[i+2:], []byte("*/"))
		} else {
			for end < len(b) && b[end] != '\n' && b[end] != '\r' {
				end++
			}
		}
		found = append(found, string(b[i:end]))
		i = end - 1
	}
	return found
}

// removeItem takes member or element i out of the container n. Comments inside
// it stay where it was: they are not ours.
func removeItem(b []byte, n *node, i int) []byte {
	it := n.items[i]
	comments := commentsIn(b[it.start:it.val.end])
	eol, indent := lineEnding(string(b)), lineIndent(b, it.start)
	if i < len(n.items)-1 {
		kept := ""
		for _, c := range comments {
			kept += c + eol + indent
		}
		next := n.items[i+1].start
		if string(bytes.TrimSpace(b[it.val.end:next])) == "," {
			return splice(b, it.start, next, kept)
		}
		return splice(b, skipSpaceBack(b, it.start), it.comma+1, kept)
	}
	start, end := skipSpaceBack(b, it.start), it.val.end
	if it.comma >= 0 {
		end = it.comma + 1
	}
	if nl := bytes.IndexByte(b[start:it.start], '\n'); nl >= 0 && end < len(b) && b[end] != '\r' && b[end] != '\n' && inLineComment(b, start) {
		start += nl + 1
	}
	kept := ""
	for _, c := range comments {
		kept += eol + indent + c
	}
	if len(comments) > 0 && !bytes.HasPrefix(b[end:], []byte("\n")) && !bytes.HasPrefix(b[end:], []byte("\r")) {
		kept += eol + indent
	}
	b = splice(b, start, end, kept)
	if it.comma < 0 && i > 0 {
		comma := n.items[i-1].comma
		b = splice(b, comma, comma+1, "")
	}
	return b
}

func lineIndent(b []byte, i int) string {
	from := bytes.LastIndexByte(b[:i], '\n') + 1
	to := from
	for to < len(b) && (b[to] == ' ' || b[to] == '\t') {
		to++
	}
	return string(b[from:to])
}

func indentUnit(b []byte) string {
	for _, line := range strings.Split(string(b), "\n") {
		if rest := strings.TrimLeft(line, " \t"); rest != line && strings.HasPrefix(rest, `"`) {
			return line[:len(line)-len(rest)]
		}
	}
	return "  "
}

// render writes v on one line, or indented to sit at prefix.
func render(b []byte, v any, multiline bool, prefix string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if multiline {
		enc.SetIndent(prefix, indentUnit(b))
	}
	_ = enc.Encode(v) // only strings, numbers, maps and slices are written
	return strings.ReplaceAll(strings.TrimSuffix(buf.String(), "\n"), "\n", lineEnding(string(b)))
}

// appendItem adds a last member (or element, when n is an array) to n, in the
// style of its surroundings. parent is nil for the document itself.
func appendItem(b []byte, parent, n *node, key string, v any) []byte {
	eol := lineEnding(string(b))
	multiline := bytes.ContainsRune(b[n.start:n.end], '\n')
	text := func(child string, multi bool) string {
		value := render(b, v, multi, child)
		if n.open == '[' {
			return value
		}
		colon := ":"
		if multi || bytes.Contains(b, []byte(`": `)) {
			colon = ": "
		}
		return render(b, key, false, "") + colon + value
	}
	if len(n.items) == 0 {
		if parent != nil {
			multiline = multiline || bytes.ContainsRune(b[parent.start:parent.end], '\n')
		} else {
			multiline = string(bytes.TrimSpace(b)) == "{}" || bytes.ContainsRune(b, '\n')
		}
		inner := string(b[n.start+1 : n.end-1])
		content := strings.TrimRight(inner, " \t\r\n")
		if !multiline {
			return splice(b, n.start+1, n.end-1, content+text("", false))
		}
		closing := lineIndent(b, n.start)
		child := closing + indentUnit(b)
		tail := inner[len(content):]
		if content == "" || !strings.Contains(tail, "\n") {
			tail = eol + closing
		}
		return splice(b, n.start+1, n.end-1, content+eol+child+text(child, true)+tail)
	}
	last := n.items[len(n.items)-1]
	sep := string(b[skipSpaceBack(b, last.start):last.start])
	child := lineIndent(b, last.start)
	switch {
	case strings.Contains(sep, "\n"):
		sep = eol + child
	case sep == "" && (multiline || len(n.items) == 1 && bytes.Contains(b, []byte(`": `))):
		sep = " "
	}
	after := last.val.end
	if last.comma >= 0 {
		after = last.comma + 1
	}
	at := sameLineComment(b, after)
	if at > after && !strings.Contains(sep, "\n") && inLineComment(b, at) {
		sep = eol + child
	}
	added := sep + text(child, multiline)
	if last.comma >= 0 {
		return splice(b, at, at, added+",")
	}
	b = splice(b, at, at, added)
	return splice(b, last.val.end, last.val.end, ",")
}

// replaceValue writes v over n, on one line if n was.
func replaceValue(b []byte, n *node, v any) []byte {
	multiline := bytes.ContainsRune(b[n.start:n.end], '\n')
	return splice(b, n.start, n.end, render(b, v, multiline, lineIndent(b, n.start)))
}
