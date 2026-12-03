package compact

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"
	"unicode"
)

type astEdit struct {
	start       int
	end         int
	replacement string
}

func foldASTSkeleton(original, id, recoverCmd string) string {
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	if original == "" {
		return original
	}

	if view, ok := foldGoAST(original, id, recoverCmd); ok && compactEnough(original, view) {
		return view
	}
	if looksLikePython(original) {
		if view, ok := foldPythonSkeleton(original, id, recoverCmd); ok && compactEnough(original, view) {
			return view
		}
		return original
	}
	if looksLikeJSTS(original) {
		if view, ok := foldJSTSSkeleton(original, id, recoverCmd); ok && compactEnough(original, view) {
			return view
		}
		return original
	}
	return original
}

func formatASTMarker(commentPrefix, indent string, omitted, startLine, endLine int, recoverCmd, id string) string {
	return fmt.Sprintf("%s%s [hypercompact: omitted %d body lines (original lines %d-%d); recover: %s %s --lines %d:%d]\n",
		indent, commentPrefix, omitted, startLine, endLine, recoverCmd, id, startLine, endLine)
}

func applyASTEdits(original string, edits []astEdit) string {
	if len(edits) == 0 {
		return original
	}
	var b strings.Builder
	b.Grow(len(original))
	cursor := 0
	for _, e := range edits {
		if e.start < cursor || e.end < e.start || e.end > len(original) {
			continue
		}
		b.WriteString(original[cursor:e.start])
		b.WriteString(e.replacement)
		cursor = e.end
	}
	b.WriteString(original[cursor:])
	return b.String()
}

func leadingWhitespace(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			return s[:i]
		}
	}
	return s
}

func lineStartOffset(s string, offset int) int {
	if offset > len(s) {
		offset = len(s)
	}
	for offset > 0 && s[offset-1] != '\n' {
		offset--
	}
	return offset
}

func lineEndOffsetAfterNewline(s string, offset int) int {
	for offset < len(s) {
		if s[offset] == '\n' {
			return offset + 1
		}
		offset++
	}
	return -1
}

// --- Go AST skeletonization ---

func foldGoAST(original, id, recoverCmd string) (string, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", original, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil || file == nil || !file.Package.IsValid() {
		return "", false
	}

	var edits []astEdit
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		lpos := fset.Position(fn.Body.Lbrace)
		rpos := fset.Position(fn.Body.Rbrace)
		lbraceLine := lpos.Line
		rbraceLine := rpos.Line
		if rbraceLine-lbraceLine < 3 {
			continue
		}
		if len(fn.Body.List) > 0 {
			firstLine := fset.Position(fn.Body.List[0].Pos()).Line
			lastLine := fset.Position(fn.Body.List[len(fn.Body.List)-1].End()).Line
			if firstLine == lbraceLine || lastLine == rbraceLine {
				continue
			}
		}

		replaceStart := lineEndOffsetAfterNewline(original, lpos.Offset)
		replaceEnd := lineStartOffset(original, rpos.Offset)
		if replaceStart < 0 || replaceEnd < replaceStart {
			continue
		}
		startLine := lbraceLine + 1
		endLine := rbraceLine - 1
		omitted := endLine - startLine + 1
		if omitted < 2 {
			continue
		}
		indent := leadingWhitespace(original[lineStartOffset(original, lpos.Offset):lpos.Offset]) + "\t"
		edits = append(edits, astEdit{
			start:       replaceStart,
			end:         replaceEnd,
			replacement: formatASTMarker("//", indent, omitted, startLine, endLine, recoverCmd, id),
		})
	}

	if len(edits) == 0 {
		return "", false
	}
	return applyASTEdits(original, edits), true
}

// --- Python indentation-aware skeletonization ---

func looksLikePython(original string) bool {
	if strings.HasPrefix(original, "#!/usr/bin/env python") || strings.HasPrefix(original, "#!/usr/bin/python") {
		return true
	}
	defCount := 0
	lines := strings.SplitAfter(original, "\n")
	limit := len(lines)
	if limit > 200 {
		limit = 200
	}
	for _, line := range lines[:limit] {
		tl := strings.TrimSpace(line)
		if strings.HasPrefix(tl, "def ") || strings.HasPrefix(tl, "async def ") {
			if !strings.Contains(tl, "{") {
				defCount++
			}
		}
	}
	return defCount > 0
}

func foldPythonSkeleton(original, id, recoverCmd string) (string, bool) {
	lines := strings.SplitAfter(original, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return "", false
	}

	var b strings.Builder
	b.Grow(len(original))
	folded := false

	for i := 0; i < len(lines); {
		tl := strings.TrimLeft(lines[i], " \t")
		if !strings.HasPrefix(tl, "def ") && !strings.HasPrefix(tl, "async def ") {
			b.WriteString(lines[i])
			i++
			continue
		}

		defIndent := leadingWhitespace(lines[i])
		sigEnd := findPythonSigEnd(lines, i)
		if sigEnd < 0 {
			b.WriteString(lines[i])
			i++
			continue
		}

		bodyStart := sigEnd + 1
		bodyEnd := findPythonBodyEnd(lines, bodyStart, len(defIndent))
		if bodyEnd <= bodyStart {
			for k := i; k <= sigEnd; k++ {
				b.WriteString(lines[k])
			}
			i = sigEnd + 1
			continue
		}

		dsEnd, hasDocstring := findPythonDocstring(lines, bodyStart, bodyEnd)
		omitStart := bodyStart
		if hasDocstring {
			omitStart = dsEnd + 1
		}

		omitted := bodyEnd - omitStart
		if omitted < 2 {
			for k := i; k <= sigEnd; k++ {
				b.WriteString(lines[k])
			}
			i = sigEnd + 1
			continue
		}

		for k := i; k < omitStart; k++ {
			b.WriteString(lines[k])
		}

		bodyIndent := defIndent + "    "
		for k := omitStart; k < bodyEnd; k++ {
			if strings.TrimSpace(lines[k]) != "" {
				bodyIndent = leadingWhitespace(lines[k])
				break
			}
		}

		startLine := omitStart + 1
		endLine := bodyEnd
		b.WriteString(formatASTMarker("#", bodyIndent, omitted, startLine, endLine, recoverCmd, id))
		if !hasDocstring {
			b.WriteString(bodyIndent)
			b.WriteString("pass\n")
		}
		folded = true
		i = bodyEnd
	}

	if !folded {
		return "", false
	}
	return b.String(), true
}

func findPythonSigEnd(lines []string, start int) int {
	depth := 0
	var quote string
	escaped := false

	for j := start; j < len(lines); j++ {
		line := lines[j]
		lastCodeByte := byte(0)
		for k := 0; k < len(line); k++ {
			c := line[k]
			if quote != "" {
				if escaped {
					escaped = false
					continue
				}
				if c == '\\' {
					escaped = true
					continue
				}
				if len(quote) == 3 {
					if strings.HasPrefix(line[k:], quote) {
						k += 2
						quote = ""
					}
				} else if c == quote[0] {
					quote = ""
				}
				continue
			}

			if c == '#' {
				break
			}
			if strings.HasPrefix(line[k:], `"""`) {
				quote = `"""`
				k += 2
				continue
			}
			if strings.HasPrefix(line[k:], `'''`) {
				quote = `'''`
				k += 2
				continue
			}
			if c == '"' || c == '\'' {
				quote = string(c)
				continue
			}
			switch c {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				if depth > 0 {
					depth--
				}
			}
			if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
				lastCodeByte = c
			}
		}
		if quote == "" && depth == 0 && lastCodeByte == ':' {
			return j
		}
	}
	return -1
}

func findPythonBodyEnd(lines []string, bodyStart, defIndentLen int) int {
	k := bodyStart
	for k < len(lines) {
		trimmed := strings.TrimSpace(lines[k])
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			if len(leadingWhitespace(lines[k])) <= defIndentLen {
				break
			}
		}
		k++
	}
	for k > bodyStart {
		trimmed := strings.TrimSpace(lines[k-1])
		if trimmed == "" || (strings.HasPrefix(trimmed, "#") && len(leadingWhitespace(lines[k-1])) <= defIndentLen) {
			k--
		} else {
			break
		}
	}
	return k
}

func findPythonDocstring(lines []string, bodyStart, bodyEnd int) (int, bool) {
	ds := bodyStart
	for ds < bodyEnd && strings.TrimSpace(lines[ds]) == "" {
		ds++
	}
	if ds >= bodyEnd {
		return -1, false
	}
	trimmed := strings.TrimSpace(lines[ds])
	for _, prefix := range []string{"r", "u", "b", "f", "fr", "rf", "R", "U", "B", "F", ""} {
		rest, ok := strings.CutPrefix(trimmed, prefix)
		if !ok {
			continue
		}
		var q string
		if strings.HasPrefix(rest, `"""`) {
			q = `"""`
		} else if strings.HasPrefix(rest, `'''`) {
			q = `'''`
		}
		if q == "" {
			continue
		}
		afterOpen := rest[3:]
		if idx := strings.Index(afterOpen, q); idx >= 0 {
			if strings.TrimSpace(afterOpen[idx+3:]) == "" {
				return ds, true
			}
			return -1, false
		}
		for k := ds + 1; k < bodyEnd; k++ {
			if idx := strings.Index(lines[k], q); idx >= 0 {
				if strings.TrimSpace(lines[k][idx+3:]) == "" {
					return k, true
				}
				return -1, false
			}
		}
		return -1, false
	}
	return -1, false
}

// --- JS/TS brace-aware skeletonization ---

func looksLikeJSTS(original string) bool {
	for _, marker := range []string{
		"function ", "async function ", "export function ", "export default function ",
		"interface ", "=> {", "export class ", "export default class ",
	} {
		if strings.Contains(original, marker) {
			return true
		}
	}
	return strings.Contains(original, "import ") && strings.Contains(original, " from ")
}

func computeLineStarts(s string) []int {
	starts := []int{0}
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func offsetToLine(lineStarts []int, offset int) int {
	idx := sort.Search(len(lineStarts), func(i int) bool {
		return lineStarts[i] > offset
	})
	return idx // 1-based line number
}

func canPrecedeRegex(prevNonSpace byte, prevWord string) bool {
	if prevNonSpace == 0 {
		return true
	}
	switch prevWord {
	case "return", "typeof", "void", "delete", "throw", "case", "in", "of", "await", "yield", "else", "do":
		return true
	}
	switch prevNonSpace {
	case '=', '(', '[', '{', ',', ';', ':', '?', '!', '&', '|', '^', '~', '+', '-', '*', '/', '%', '<', '>':
		return true
	}
	return false
}

func skipJSStringOrComment(s string, i int, prevNonSpace byte, prevWord string) (int, bool) {
	if i+1 < len(s) && s[i] == '/' && s[i+1] == '/' {
		j := i + 2
		for j < len(s) && s[j] != '\n' {
			j++
		}
		return j, true
	}
	if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
		j := i + 2
		for j+1 < len(s) && !(s[j] == '*' && s[j+1] == '/') {
			j++
		}
		if j+1 < len(s) {
			return j + 2, true
		}
		return len(s), true
	}
	if s[i] == '\'' || s[i] == '"' {
		q := s[i]
		j := i + 1
		for j < len(s) {
			if s[j] == '\\' {
				j += 2
				continue
			}
			if s[j] == q {
				return j + 1, true
			}
			j++
		}
		return len(s), true
	}
	if s[i] == '`' {
		j := i + 1
		tmplDepth := 0
		for j < len(s) {
			if s[j] == '\\' {
				j += 2
				continue
			}
			if tmplDepth == 0 && s[j] == '`' {
				return j + 1, true
			}
			if s[j] == '$' && j+1 < len(s) && s[j+1] == '{' {
				tmplDepth++
				j += 2
				continue
			}
			if tmplDepth > 0 && s[j] == '}' {
				tmplDepth--
				j++
				continue
			}
			j++
		}
		return len(s), true
	}
	if s[i] == '/' && canPrecedeRegex(prevNonSpace, prevWord) {
		j := i + 1
		inClass := false
		for j < len(s) && s[j] != '\n' {
			if s[j] == '\\' {
				j += 2
				continue
			}
			if s[j] == '[' {
				inClass = true
			} else if s[j] == ']' {
				inClass = false
			} else if s[j] == '/' && !inClass {
				j++
				for j < len(s) && unicode.IsLetter(rune(s[j])) {
					j++
				}
				return j, true
			}
			j++
		}
	}
	return i, false
}

func findMatchingBrace(s string, lbrace int) int {
	depth := 1
	var prevNonSpace byte
	prevWord := ""
	i := lbrace + 1
	for i < len(s) {
		if next, skipped := skipJSStringOrComment(s, i, prevNonSpace, prevWord); skipped {
			prevNonSpace = '"'
			prevWord = ""
			i = next
			continue
		}
		c := s[i]
		if isIdentStart(c) {
			start := i
			for i < len(s) && isIdentPart(s[i]) {
				i++
			}
			prevWord = s[start:i]
			prevNonSpace = s[i-1]
			continue
		}
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
			if depth == 0 {
				return i
			}
		}
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			prevNonSpace = c
			prevWord = ""
		}
		i++
	}
	return -1
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func foldJSTSSkeleton(original, id, recoverCmd string) (string, bool) {
	lineStarts := computeLineStarts(original)
	var edits []astEdit

	braceDepth := 0
	var classDepths []int
	parenDepth := 0

	pendingFunc := false
	pendingClass := false
	pendingNonFuncDecl := false
	sawArrow := false
	sawMethodParen := false

	var prevNonSpace byte
	prevWord := ""

	for i := 0; i < len(original); {
		if next, skipped := skipJSStringOrComment(original, i, prevNonSpace, prevWord); skipped {
			prevNonSpace = '"'
			prevWord = ""
			i = next
			continue
		}

		c := original[i]
		if isIdentStart(c) {
			start := i
			for i < len(original) && isIdentPart(original[i]) {
				i++
			}
			word := original[start:i]
			inClass := len(classDepths) > 0 && braceDepth == classDepths[len(classDepths)-1]
			if braceDepth == 0 {
				switch word {
				case "function":
					pendingFunc = true
				case "class":
					pendingClass = true
				case "interface", "enum", "type":
					pendingNonFuncDecl = true
				}
			} else if inClass {
				if word == "if" || word == "for" || word == "while" || word == "switch" || word == "catch" {
					sawMethodParen = false
				}
			}
			prevWord = word
			prevNonSpace = original[i-1]
			continue
		}

		if c == '=' && i+1 < len(original) && original[i+1] == '>' {
			if braceDepth == 0 && !pendingNonFuncDecl {
				sawArrow = true
			}
			prevNonSpace = '>'
			prevWord = ""
			i += 2
			continue
		}

		switch c {
		case '(':
			parenDepth++
			sawMethodParen = false
		case ')':
			if parenDepth > 0 {
				parenDepth--
				if parenDepth == 0 && len(classDepths) > 0 && braceDepth == classDepths[len(classDepths)-1] {
					sawMethodParen = true
				}
			}
		case ';':
			if braceDepth == 0 {
				pendingFunc = false
				pendingClass = false
				pendingNonFuncDecl = false
				sawArrow = false
			}
			sawMethodParen = false
		case '{':
			inClass := len(classDepths) > 0 && braceDepth == classDepths[len(classDepths)-1]
			isClassOpen := braceDepth == 0 && pendingClass
			isFuncOpen := (braceDepth == 0 && (pendingFunc || sawArrow) && !pendingNonFuncDecl) ||
				(inClass && sawMethodParen)

			pendingFunc = false
			pendingClass = false
			pendingNonFuncDecl = false
			sawArrow = false
			sawMethodParen = false

			if isFuncOpen {
				rbrace := findMatchingBrace(original, i)
				if rbrace > i {
					lbraceLine := offsetToLine(lineStarts, i)
					rbraceLine := offsetToLine(lineStarts, rbrace)
					if rbraceLine-lbraceLine >= 3 {
						replaceStart := lineEndOffsetAfterNewline(original, i)
						replaceEnd := lineStartOffset(original, rbrace)
						afterLbrace := strings.TrimSpace(original[i+1 : replaceStart])
						beforeRbrace := strings.TrimSpace(original[replaceEnd:rbrace])
						if replaceStart > 0 && replaceEnd >= replaceStart && afterLbrace == "" && beforeRbrace == "" {
							startLine := lbraceLine + 1
							endLine := rbraceLine - 1
							omitted := endLine - startLine + 1
							if omitted >= 2 {
								lStart := lineStartOffset(original, i)
								indent := leadingWhitespace(original[lStart:i]) + "  "
								edits = append(edits, astEdit{
									start:       replaceStart,
									end:         replaceEnd,
									replacement: formatASTMarker("//", indent, omitted, startLine, endLine, recoverCmd, id),
								})
								prevNonSpace = '}'
								prevWord = ""
								i = rbrace + 1
								continue
							}
						}
					}
				}
			}

			braceDepth++
			if isClassOpen {
				classDepths = append(classDepths, braceDepth)
			}
		case '}':
			if len(classDepths) > 0 && braceDepth == classDepths[len(classDepths)-1] {
				classDepths = classDepths[:len(classDepths)-1]
			}
			if braceDepth > 0 {
				braceDepth--
			}
			sawMethodParen = false
		}

		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			prevNonSpace = c
			prevWord = ""
		}
		i++
	}

	if len(edits) == 0 {
		return "", false
	}
	return applyASTEdits(original, edits), true
}
