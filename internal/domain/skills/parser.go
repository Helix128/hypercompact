package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// EstimateTokens approximates token count (~4 chars/token).
func EstimateTokens(s string) int {
	if s == "" {
		return 0
	}
	return (len(s) + 3) / 4
}

// ComputeContentHash returns a deterministic SHA-256 hex digest across SKILL.md and sorted extra files.
func ComputeContentHash(raw string, extraFiles []ExtraFile) string {
	h := sha256.New()
	h.Write([]byte("raw:"))
	h.Write([]byte(raw))
	if len(extraFiles) > 0 {
		sorted := make([]ExtraFile, len(extraFiles))
		copy(sorted, extraFiles)
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].RelPath < sorted[j].RelPath
		})
		for _, ef := range sorted {
			h.Write([]byte("\x00file:"))
			h.Write([]byte(ef.RelPath))
			h.Write([]byte(":"))
			h.Write([]byte(ef.Kind))
			h.Write([]byte(":"))
			h.Write([]byte(ef.Content))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ParseSkillMarkdown parses SKILL.md frontmatter, splits sections into a modular tree, and attaches extra files.
func ParseSkillMarkdown(id, sourcePath, rootDir, raw string, extraFiles []ExtraFile) SkillDoc {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	name, desc, body := parseFrontmatter(norm)
	if name == "" {
		name = id
	}
	if id == "" {
		id = slugify(name)
	}

	nodes := splitMarkdownSections(body, name)

	if len(extraFiles) > 0 {
		sorted := make([]ExtraFile, len(extraFiles))
		copy(sorted, extraFiles)
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].RelPath < sorted[j].RelPath
		})
		for _, ef := range sorted {
			kind := ef.Kind
			if kind != "script" {
				kind = "reference"
			}
			prefix := "ref/"
			if kind == "script" {
				prefix = "script/"
			}
			content := strings.TrimSpace(strings.ReplaceAll(ef.Content, "\r\n", "\n"))
			if content == "" {
				continue
			}
			nodes = append(nodes, SkillNode{
				ID:      prefix + strings.TrimLeft(ef.RelPath, "/"),
				Title:   ef.RelPath,
				Kind:    kind,
				Summary: summarizeText(content, 120),
				RelPath: ef.RelPath,
				Content: content,
				Tokens:  EstimateTokens(content),
			})
		}
	}

	totalTokens := 0
	for _, n := range nodes {
		totalTokens += n.Tokens
	}

	return SkillDoc{
		ID:          id,
		Name:        name,
		Description: desc,
		SourcePath:  sourcePath,
		RootDir:     rootDir,
		ContentHash: ComputeContentHash(norm, extraFiles),
		TotalTokens: totalTokens,
		Nodes:       nodes,
	}
}

// BuildOutline returns compact Level-1 node outlines for a SkillDoc.
func BuildOutline(doc SkillDoc) []NodeOutline {
	out := make([]NodeOutline, 0, len(doc.Nodes))
	for _, n := range doc.Nodes {
		out = append(out, NodeOutline{
			ID:      n.ID,
			Title:   n.Title,
			Kind:    n.Kind,
			Summary: n.Summary,
			Tokens:  n.Tokens,
		})
	}
	return out
}

func parseFrontmatter(raw string) (name, desc, body string) {
	if !strings.HasPrefix(raw, "---\n") {
		return "", "", raw
	}
	rest := raw[4:]
	endIdx := strings.Index(rest, "\n---\n")
	sepLen := 5
	if endIdx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			endIdx = len(rest) - 4
			sepLen = 4
		} else {
			return "", "", raw
		}
	}
	fm := rest[:endIdx]
	body = strings.TrimLeft(rest[endIdx+sepLen:], "\n")

	lines := strings.Split(fm, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		val := strings.TrimSpace(line[colon+1:])

		if val == "|" || val == ">" || val == "|-" || val == ">-" {
			var block []string
			for i+1 < len(lines) {
				next := lines[i+1]
				if len(next) > 0 && (next[0] == ' ' || next[0] == '\t') {
					block = append(block, strings.TrimSpace(next))
					i++
					continue
				}
				if strings.TrimSpace(next) == "" {
					i++
					continue
				}
				break
			}
			val = strings.Join(block, " ")
		} else {
			val = unquoteYAML(val)
		}

		switch strings.ToLower(key) {
		case "name":
			name = val
		case "description":
			desc = val
		}
	}
	return name, desc, body
}

func unquoteYAML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func splitMarkdownSections(body, fallbackTitle string) []SkillNode {
	lines := strings.Split(body, "\n")
	type rawSection struct {
		title string
		lines []string
	}

	var sections []rawSection
	current := rawSection{title: "Overview"}
	inFence := false
	fenceChar := byte(0)

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			ch := trimmed[0]
			if !inFence {
				inFence = true
				fenceChar = ch
			} else if fenceChar == ch {
				inFence = false
				fenceChar = 0
			}
		}

		if !inFence {
			if title, ok := parseSectionHeading(line); ok {
				if len(current.lines) > 0 || current.title != "Overview" {
					sections = append(sections, current)
				}
				current = rawSection{title: title, lines: []string{line}}
				continue
			}
		}
		current.lines = append(current.lines, line)
	}
	if len(current.lines) > 0 || len(sections) == 0 {
		sections = append(sections, current)
	}

	var nodes []SkillNode
	seenIDs := make(map[string]int)
	secIdx := 0
	for _, sec := range sections {
		content := strings.TrimSpace(strings.Join(sec.lines, "\n"))
		if content == "" {
			continue
		}
		var id string
		if sec.title == "Overview" && len(nodes) == 0 {
			id = "overview"
		} else {
			secIdx++
			slug := slugify(sec.title)
			if slug == "" {
				slug = "section"
			}
			id = fmt.Sprintf("s%d-%s", secIdx, slug)
		}
		if count := seenIDs[id]; count > 0 {
			id = fmt.Sprintf("%s-%d", id, count+1)
		}
		seenIDs[id]++

		title := sec.title
		if title == "" {
			title = fallbackTitle
		}
		nodes = append(nodes, SkillNode{
			ID:      id,
			Title:   title,
			Kind:    "section",
			Summary: summarizeSection(content, title, 120),
			Content: content,
			Tokens:  EstimateTokens(content),
		})
	}
	return nodes
}

func parseSectionHeading(line string) (string, bool) {
	if strings.HasPrefix(line, "## ") {
		return strings.TrimSpace(line[3:]), true
	}
	if strings.HasPrefix(line, "### ") {
		return strings.TrimSpace(line[4:]), true
	}
	return "", false
}

func summarizeSection(content, title string, maxChars int) string {
	lines := strings.Split(content, "\n")
	var kept []string
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			continue
		}
		kept = append(kept, t)
		if len(strings.Join(kept, " ")) >= maxChars {
			break
		}
	}
	if len(kept) == 0 {
		return truncateString(title, maxChars)
	}
	return truncateString(strings.Join(kept, " "), maxChars)
}

func summarizeText(content string, maxChars int) string {
	lines := strings.Split(content, "\n")
	var kept []string
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		kept = append(kept, t)
		if len(strings.Join(kept, " ")) >= maxChars {
			break
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return truncateString(strings.Join(kept, " "), maxChars)
}

func truncateString(s string, maxChars int) string {
	if maxChars <= 0 || len(s) <= maxChars {
		return s
	}
	if maxChars <= 3 {
		return s[:maxChars]
	}
	return strings.TrimSpace(s[:maxChars-3]) + "..."
}

func slugify(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}
