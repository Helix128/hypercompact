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
	cmd := exec.Command(powershell, "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(data))
	// Started from PowerShell 7, 5.1 inherits a module path that hides commands
	// such as Get-FileHash. Its own modules go first; added folders stay.
	cmd.Env = append(os.Environ(), "PSModulePath="+filepath.Join(filepath.Dir(powershell), "Modules")+";"+os.Getenv("PSModulePath"))
	return cmd
}
