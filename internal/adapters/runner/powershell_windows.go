package runner

import (
	"encoding/base64"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"unicode/utf16"
)

func powerShellCommand(script string) *exec.Cmd {
	powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	// -EncodedCommand preserves native quoting while leaving stdin available
	// to the wrapped process. Explicitly return the wrapped command's status.
	wrapped := "& {\n" + script + "\n}\nif (-not $?) { if ($LASTEXITCODE) { exit $LASTEXITCODE }; exit 1 }"
	units := utf16.Encode([]rune(wrapped))
	data := make([]byte, 2*len(units))
	for i, unit := range units {
		binary.LittleEndian.PutUint16(data[2*i:], unit)
	}
	return exec.Command(powershell, "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(data))
}
