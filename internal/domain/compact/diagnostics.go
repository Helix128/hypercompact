package compact

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// DiagnosticsColumnarV1 is the versioned kind for single-file and multi-file
// compiler diagnostic groups.
const DiagnosticsColumnarV1 = "codec/v1/diagnostics-columnar"

var compilerDiagnostic = regexp.MustCompile(`^([A-Za-z0-9_./-]+):([1-9][0-9]{0,8}):([1-9][0-9]{0,8}): ((?:fatal error|error|warning|note)(?:\[[A-Z0-9]+\])?: [^\x00-\x1f\x7f]+)$`)

func diagnosticsColumnarView(original, pointer string, allowMultiFile bool) (string, bool) {
	body, hasLF := strings.CutSuffix(original, "\n")
	if !hasLF || !utf8.ValidString(original) {
		return "", false
	}
	lines := strings.Split(body, "\n")
	if len(lines) < 4 {
		return "", false
	}

	var firstFile, currentFile string
	singleFile := true
	var absBuf strings.Builder

	for i, line := range lines {
		fields := compilerDiagnostic.FindStringSubmatch(line)
		if fields == nil {
			return "", false
		}
		file := fields[1]
		if i == 0 {
			firstFile = file
		} else if file != firstFile {
			if !allowMultiFile {
				return "", false
			}
			singleFile = false
		}
		if file != currentFile {
			if currentFile == "" {
				absBuf.WriteString("File: " + file + "\nLine:Column: Diagnostic\n")
			} else {
				absBuf.WriteString("File: " + file + "\n")
			}
			currentFile = file
		}
		absBuf.WriteString(fields[2] + ":" + fields[3] + ": " + fields[4] + "\n")
	}

	colOut := absBuf.String() + pointer
	if !singleFile && len(colOut) >= len(original) {
		return "", false
	}
	return colOut, true
}
