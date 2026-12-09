package trajectory

import (
	"context"
	"regexp"
	"strings"
)

// Checkpoint holds an anchored, structured summary of a trajectory.
type Checkpoint struct {
	UserIntent        string
	HardConstraints   []string
	VerifiedDecisions []string
	ArtifactManifest  []string
	NegativeEvidence  []string
	NextStep          string
}

// CheckpointResult wraps the output of an asynchronous checkpoint build.
type CheckpointResult struct {
	Checkpoint Checkpoint
	Err        error
}

var (
	hcHooksRefRe   = regexp.MustCompile(`(?:hypercomp|hc-hooks)\s+show\s+[A-Za-z0-9._:/-]+`)
	slashPathRe    = regexp.MustCompile(`(?:\.{0,2}/)?(?:[A-Za-z0-9_.-]+/)+[A-Za-z0-9_.-]+`)
	extFilenameRe  = regexp.MustCompile(`\b[A-Za-z0-9_-]+\.(?:go|mod|sum|ts|tsx|js|jsx|py|md|json|yaml|yml|toml|sh|sql|txt)\b`)
	nonZeroExitRe  = regexp.MustCompile(`(?i)\b(?:exit\s+(?:status|code)|exited\s+with\s+code)\s+[1-9]\d*\b`)
	failTestMarker = regexp.MustCompile(`(?:--- FAIL:\s+\S+|(?m)^FAIL\t\S+)`)

	negTestFailRe  = regexp.MustCompile(`(?:^|\s)(?:--- FAIL:|FAIL\t|FAIL\s+\S+|panic:|AssertionError)`)
	negErrorLineRe = regexp.MustCompile(`(?i)(?:^(?:error|fatal|err!)\b|\b(?:error|fatal):|\bcompilation failed\b|\bbuild failed\b|\bundefined:\s|\bcannot\s+)`)
	zeroErrorRe    = regexp.MustCompile(`(?i)\b(?:0\s+errors?|no\s+errors?|(?:exit\s+(?:status|code)|exited\s+with\s+code)\s+0)\b`)
)

func appendUnique(dst []string, seen map[string]struct{}, item string) []string {
	item = strings.TrimSpace(item)
	if item == "" {
		return dst
	}
	if _, ok := seen[item]; ok {
		return dst
	}
	seen[item] = struct{}{}
	return append(dst, item)
}

func appendUniqueVerbatim(dst []string, seen map[string]struct{}, line string) []string {
	line = strings.TrimRight(line, "\r")
	if strings.TrimSpace(line) == "" {
		return dst
	}
	if _, ok := seen[line]; ok {
		return dst
	}
	seen[line] = struct{}{}
	return append(dst, line)
}

func isURLMatch(text string, start int) bool {
	if start >= 3 && text[start-3:start] == "://" {
		return true
	}
	if start >= 2 && text[start-2:start] == ":/" {
		return true
	}
	return false
}

// ExtractMechanicalManifest deterministically extracts file paths, hypercomp/hc-hooks
// artifact references, and non-zero exit/error markers from turns.
func ExtractMechanicalManifest(turns []Turn) []string {
	var manifest []string
	seen := make(map[string]struct{})

	for _, t := range turns {
		if t.ArtifactRef != "" {
			ref := strings.TrimSpace(t.ArtifactRef)
			if !strings.HasPrefix(ref, "hypercomp ") && !strings.HasPrefix(ref, "hc-hooks ") {
				ref = "hypercomp show " + ref
			}
			manifest = appendUnique(manifest, seen, ref)
		}

		if t.ToolOutput == "" {
			continue
		}

		for _, m := range hcHooksRefRe.FindAllString(t.ToolOutput, -1) {
			manifest = appendUnique(manifest, seen, m)
		}

		for _, idx := range slashPathRe.FindAllStringIndex(t.ToolOutput, -1) {
			if isURLMatch(t.ToolOutput, idx[0]) {
				continue
			}
			candidate := strings.TrimRight(t.ToolOutput[idx[0]:idx[1]], ".,:;)]}\"'")
			if strings.Contains(candidate, "://") || candidate == "/" || candidate == "./" || candidate == "../" {
				continue
			}
			manifest = appendUnique(manifest, seen, candidate)
		}

		for _, m := range extFilenameRe.FindAllString(t.ToolOutput, -1) {
			manifest = appendUnique(manifest, seen, m)
		}

		for _, m := range nonZeroExitRe.FindAllString(t.ToolOutput, -1) {
			manifest = appendUnique(manifest, seen, m)
		}

		for _, m := range failTestMarker.FindAllString(t.ToolOutput, -1) {
			manifest = appendUnique(manifest, seen, m)
		}
	}

	return manifest
}

// ExtractNegativeEvidence captures failed tests, non-zero exits, and error
// lines verbatim from turn tool outputs so they are never smoothed away.
func ExtractNegativeEvidence(turns []Turn) []string {
	var evidence []string
	seen := make(map[string]struct{})

	for _, t := range turns {
		if t.ToolOutput == "" {
			continue
		}
		lines := strings.Split(t.ToolOutput, "\n")
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "[hypercompact: masked observation") {
				continue
			}
			if zeroErrorRe.MatchString(trimmed) && !nonZeroExitRe.MatchString(trimmed) && !negTestFailRe.MatchString(trimmed) {
				continue
			}
			if nonZeroExitRe.MatchString(trimmed) || negTestFailRe.MatchString(trimmed) || negErrorLineRe.MatchString(trimmed) {
				evidence = appendUniqueVerbatim(evidence, seen, line)
			}
		}
	}

	return evidence
}

func renderList(b *strings.Builder, items []string) {
	if len(items) == 0 {
		b.WriteString("- _None_\n")
		return
	}
	for _, item := range items {
		b.WriteString("- ")
		b.WriteString(item)
		b.WriteByte('\n')
	}
}

// Render formats the checkpoint as deterministic, structured markdown sections.
func (c Checkpoint) Render() string {
	var b strings.Builder
	b.WriteString("# Session Checkpoint\n\n")

	b.WriteString("## User Intent\n")
	if strings.TrimSpace(c.UserIntent) == "" {
		b.WriteString("_None_\n\n")
	} else {
		b.WriteString(strings.TrimSpace(c.UserIntent))
		b.WriteString("\n\n")
	}

	b.WriteString("## Hard Constraints\n")
	renderList(&b, c.HardConstraints)
	b.WriteByte('\n')

	b.WriteString("## Verified Decisions\n")
	renderList(&b, c.VerifiedDecisions)
	b.WriteByte('\n')

	b.WriteString("## Artifact Manifest\n")
	renderList(&b, c.ArtifactManifest)
	b.WriteByte('\n')

	b.WriteString("## Negative Evidence\n")
	renderList(&b, c.NegativeEvidence)
	b.WriteByte('\n')

	b.WriteString("## Next Step\n")
	if strings.TrimSpace(c.NextStep) == "" {
		b.WriteString("_None_\n")
	} else {
		b.WriteString(strings.TrimSpace(c.NextStep))
		b.WriteByte('\n')
	}

	return b.String()
}

func mergeUnique(primary, secondary []string) []string {
	seen := make(map[string]struct{}, len(primary)+len(secondary))
	out := make([]string, 0, len(primary)+len(secondary))
	for _, item := range primary {
		out = appendUnique(out, seen, item)
	}
	for _, item := range secondary {
		out = appendUnique(out, seen, item)
	}
	return out
}

func mergeUniqueVerbatim(primary, secondary []string) []string {
	seen := make(map[string]struct{}, len(primary)+len(secondary))
	out := make([]string, 0, len(primary)+len(secondary))
	for _, item := range primary {
		out = appendUniqueVerbatim(out, seen, item)
	}
	for _, item := range secondary {
		out = appendUniqueVerbatim(out, seen, item)
	}
	return out
}

// PrecomputeAsync builds a checkpoint in a background goroutine (APEC-style)
// and guarantees mechanical manifest and negative evidence are preserved.
func PrecomputeAsync(
	ctx context.Context,
	turns []Turn,
	summarize func(context.Context, []Turn) (Checkpoint, error),
) <-chan CheckpointResult {
	ch := make(chan CheckpointResult, 1)
	turnsCopy := make([]Turn, len(turns))
	copy(turnsCopy, turns)

	go func() {
		defer close(ch)

		mechanicalManifest := ExtractMechanicalManifest(turnsCopy)
		negativeEvidence := ExtractNegativeEvidence(turnsCopy)

		if summarize == nil {
			ch <- CheckpointResult{
				Checkpoint: Checkpoint{
					ArtifactManifest: mechanicalManifest,
					NegativeEvidence: negativeEvidence,
				},
			}
			return
		}

		cp, err := summarize(ctx, turnsCopy)
		if err != nil {
			ch <- CheckpointResult{Checkpoint: cp, Err: err}
			return
		}

		cp.ArtifactManifest = mergeUnique(cp.ArtifactManifest, mechanicalManifest)
		cp.NegativeEvidence = mergeUniqueVerbatim(cp.NegativeEvidence, negativeEvidence)

		ch <- CheckpointResult{Checkpoint: cp}
	}()

	return ch
}
