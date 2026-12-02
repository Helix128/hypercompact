package hooks

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"hypercompact/internal/session"
)

const maxCaptureBytes = 1 << 20

// ExitError propagates the exact exit status of a wrapped command.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

type boundedCapture struct {
	buf      bytes.Buffer
	overflow bool
	direct   io.Writer
}

func (b *boundedCapture) Write(p []byte) (int, error) {
	if b.overflow {
		return b.direct.Write(p)
	}
	if b.buf.Len()+len(p) <= maxCaptureBytes {
		return b.buf.Write(p)
	}
	b.overflow = true
	if b.buf.Len() > 0 {
		if _, err := b.direct.Write(b.buf.Bytes()); err != nil {
			return 0, err
		}
		b.buf.Reset()
	}
	return b.direct.Write(p)
}

// Exec runs an attributed command directly (without a shell) and applies
// reversible compaction only when exit code == 0 and state persistence succeeds.
func Exec(args []string, stdout, stderr io.Writer) error {
	f := flag.NewFlagSet("exec", flag.ContinueOnError)
	agent := f.String("agent", "", "claude, codex, or agy")
	sessionID := f.String("session", "", "deterministic session ID")
	callID := f.String("call-id", "", "tool call ID")
	mode := f.String("mode", "compact", "observe or compact")
	mergeStderr := f.Bool("merge-stderr", false, "merge stderr into stdout")
	useShell := f.Bool("shell", false, "execute command via /bin/sh -c")
	if err := f.Parse(args); err != nil {
		return err
	}
	argv := f.Args()
	if !validAgent(*agent) || *sessionID == "" || *callID == "" || (*mode != "observe" && *mode != "compact") || len(argv) == 0 {
		return errors.New("usage: hc-hooks exec --agent AGENT --session ID --call-id ID [--mode observe|compact] [--merge-stderr] [--shell] -- CMD [ARGS...]")
	}

	var cmd *exec.Cmd
	if *useShell {
		cmd = exec.Command("/bin/sh", "-c", argv[0])
	} else {
		cmd = exec.Command(argv[0], argv[1:]...)
	}
	capOut := &boundedCapture{direct: stdout}
	cmd.Stdout = capOut
	if *mergeStderr {
		cmd.Stderr = capOut
	} else {
		cmd.Stderr = stderr
	}

	runErr := cmd.Run()
	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			return runErr
		}
	}

	if capOut.overflow {
		if exitCode != 0 {
			return &ExitError{Code: exitCode, Err: runErr}
		}
		return nil
	}

	original := capOut.buf.String()
	if exitCode != 0 {
		if _, err := io.WriteString(stdout, original); err != nil {
			return err
		}
		return &ExitError{Code: exitCode, Err: runErr}
	}

	// Best-effort persistence: fail-open to literal output in read-only sandboxes.
	presented := original
	if root, err := stateRootForAgent(*agent); err == nil {
		if s, err := session.OpenOrCreate(root, ".", *sessionID, strings.Join([]string{*agent, *mode}, "|"), "hc-hooks show"); err == nil {
			if *mode == "compact" {
				if view, err := s.ProjectAuto(*callID, original); err == nil {
					presented = view
				}
			}
			_ = s.UpdateStats(func(v *session.Stats) {
				v.HookEligible++
				v.BeforeBytes += int64(len(original))
				v.AfterBytes += int64(len(presented))
				if presented != original {
					v.HookChanged++
				}
			})
			_ = s.Close()
		}
	}

	_, err := io.WriteString(stdout, presented)
	return err
}
