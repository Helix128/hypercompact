package compact

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	goFrame         = regexp.MustCompile(`^[A-Za-z0-9_./*()[\]·-]+\([^\x00-\x1f\x7f]*\)\n$`)
	goFrameLocation = regexp.MustCompile(`^\t[^\x00-\x1f\x7f]+:[1-9][0-9]* \+0x[0-9a-f]+\n$`)
)

// repeatStackFramesV1 keeps the first exact copy of each contiguous run of
// identical Go frames. An argument, location or offset change ends the run.
func repeatStackFramesV1(original, pointer string) string {
	return repeatStackFrames(original, pointer, false)
}

func repeatStackFrames(original, pointer string, annotateOffsets bool) string {
	if (!strings.HasPrefix(original, "panic: ") && !strings.HasPrefix(original, "fatal error: ")) ||
		!utf8.ValidString(original) {
		return original
	}

	lines := strings.SplitAfter(original, "\n")
	var b strings.Builder
	changed := false
	for i := 0; i < len(lines); {
		if i+1 >= len(lines) || !goFrame.MatchString(lines[i]) || !goFrameLocation.MatchString(lines[i+1]) {
			b.WriteString(lines[i])
			i++
			continue
		}
		end := i + 2
		for end+1 < len(lines) && lines[end] == lines[i] && lines[end+1] == lines[i+1] {
			end += 2
		}
		if end-i >= 8 {
			b.WriteString(lines[i])
			b.WriteString(lines[i+1])
			fmt.Fprintf(&b, "[frame occurs %d times in original lines %d:%d]\n", (end-i)/2, i+1, end)
			changed = true
		} else {
			for _, line := range lines[i:end] {
				b.WriteString(line)
			}
			if annotateOffsets && end == i+2 && i >= 2 && end+1 < len(lines) &&
				lines[i-2] == lines[i] && lines[end] == lines[i] && lines[i-1] == lines[end+1] &&
				goFrameLocation.MatchString(lines[i-1]) {
				location := strings.TrimSuffix(lines[i+1], "\n")
				split := strings.LastIndex(location, " +")
				source, offset := location[:split], location[split+2:]
				neighbor := strings.TrimSuffix(lines[i-1], "\n")
				if neighbor[:strings.LastIndex(neighbor, " +")] == source {
					fmt.Fprintf(&b, "[Different instruction offset at %s: %s]\n", strings.TrimPrefix(source, "\t"), offset)
				}
			}
		}
		i = end
	}
	if !changed {
		return original
	}
	return b.String() + pointer
}
