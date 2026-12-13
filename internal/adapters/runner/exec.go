package runner

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"strings"

	"hypercompact/internal/adapters/anthropic"
	"hypercompact/internal/adapters/hookenv"
	store "hypercompact/internal/adapters/storage/fs"
	app "hypercompact/internal/application/hooks"
	"hypercompact/internal/domain/compact"
	"hypercompact/internal/domain/policy"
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

// boundedCapture captures up to maxCaptureBytes for the fold decision.
// When live is set, every write is also forwarded immediately.
type boundedCapture struct {
	buf      bytes.Buffer
	overflow bool
	live     bool
	direct   io.Writer
}

func (b *boundedCapture) Write(p []byte) (int, error) {
	if b.overflow {
		return b.direct.Write(p)
	}
	if b.live {
		if b.buf.Len()+len(p) <= maxCaptureBytes {
			b.buf.Write(p)
		} else {
			b.overflow = true
			b.buf.Reset()
		}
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

type outputSeen bool

func (seen *outputSeen) Write(p []byte) (int, error) {
	*seen = *seen || len(p) != 0
	return len(p), nil
}

// SemanticProjection configures the shared hook and exec opt-in at the adapter boundary.
func SemanticProjection(ctx context.Context, mode string, router bool) app.SemanticProjection {
	if !router || mode != "compact" || os.Getenv("HC_AI_FALLBACK") != "1" {
		return nil
	}
	key := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
	if key == "" {
		return nil
	}
	client := anthropic.New(key)
	return func(open app.Open, id, kind, original string, policy compact.CostPolicy) (string, error) {
		return store.ProjectSemantic(ctx, func() (*store.Store, error) {
			handle, err := open()
			if err != nil {
				return nil, err
			}
			s, ok := handle.(*store.Store)
			if !ok {
				_ = handle.Close()
				return nil, errors.New("semantic projection requires a filesystem session")
			}
			return s, nil
		}, id, kind, original, policy, client)
	}
}

// Exec runs an attributed command directly (without a shell) and applies
// reversible compaction only when exit code == 0 and state persistence succeeds.
func Exec(args []string, stdout, stderr io.Writer) error {
	_, err := ExecReport(args, stdout, stderr)
	return err
}

// ExecReport is Exec that also reports whether the printed output is a folded
// view that differs from the command's original output.
func ExecReport(args []string, stdout, stderr io.Writer) (folded bool, err error) {
	f := flag.NewFlagSet("exec", flag.ContinueOnError)
	agent := f.String("agent", "", "claude, codex, or agy")
	sessionID := f.String("session", "", "deterministic session ID")
	callID := f.String("call-id", "", "tool call ID")
	mode := f.String("mode", "compact", "observe or compact")
	mergeStderr := f.Bool("merge-stderr", false, "merge stderr into stdout")
	useShell := f.Bool("shell", false, shellHelp)
	router := f.Bool("router", os.Getenv("HC_ROUTER") == "1", "opt into cost-aware context router (experimental)")
	if err := f.Parse(args); err != nil {
		return false, err
	}
	argv := f.Args()
	if !policy.ValidAgent(*agent) || *sessionID == "" || *callID == "" || (!policy.ValidMode(*mode)) || len(argv) == 0 {
		return false, errors.New("usage: hypercomp exec --agent AGENT --session ID --call-id ID [--mode observe|compact] [--merge-stderr] [--shell] -- CMD [ARGS...]")
	}

	var cmd *exec.Cmd
	if *useShell {
		cmd, err = shellCommand(*agent, argv[0])
		if err != nil {
			return false, err
		}
	} else {
		cmd = exec.Command(argv[0], argv[1:]...)
	}
	cmd.Stdin = os.Stdin
	// Streaming tradeoff: a fold replaces the whole output after the command
	// exits, so compact mode must withhold output (up to maxCaptureBytes) until
	// then. Observe mode never rewrites output, so it streams live while still
	// capturing for session bookkeeping.
	capOut := &boundedCapture{direct: stdout, live: *mode == "observe"}
	cmd.Stdout = capOut
	var stderrSeen outputSeen
	if *mergeStderr {
		cmd.Stderr = capOut
	} else {
		cmd.Stderr = stderr
		if *mode == "compact" && (*agent == "claude" || *agent == "codex") {
			if file, ok := stderr.(*os.File); ok {
				if info, err := file.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
					// A direct terminal must remain a terminal in the child.
					stderrSeen = true
				}
			}
			if !stderrSeen {
				if stderr == nil {
					stderr = io.Discard
				}
				cmd.Stderr = io.MultiWriter(&stderrSeen, stderr)
			}
		}
	}

	// Forward SIGINT/SIGTERM so cancelling the wrapper also stops the child.
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, childSignals...)
	defer signal.Stop(sigs)
	var open app.Open
	if root, err := hookenv.StateRootForAgent(*agent); err == nil {
		open = hookenv.OpenSession(root, ".", *sessionID, *agent+"|"+*mode, true)
	}
	if err := cmd.Start(); err != nil {
		err = startError(err, stderr)
		var exitErr *ExitError
		if *agent == "codex" && open != nil && errors.As(err, &exitErr) {
			app.RecordFailure(open, exitErr.Code)
		}
		return false, err
	}
	exited := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				forwardSignal(cmd.Process, s)
			case <-exited:
				return
			}
		}
	}()
	runErr := cmd.Wait()
	close(exited)
	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = childExitCode(exitErr)
		} else {
			return false, runErr
		}
	}

	if *agent == "codex" && exitCode != 0 && open != nil {
		app.RecordFailure(open, exitCode)
	}
	if capOut.overflow {
		if exitCode != 0 {
			return false, &ExitError{Code: exitCode, Err: runErr}
		}
		return false, nil
	}

	original := capOut.buf.String()
	kind := ""
	if exitCode != 0 {
		kind = "failing-test"
	} else if !*router && policy.PersistentEffect(strings.Join(argv, " ")) && compact.PersistentApplies(original) {
		// A successful command whose effect stays on disk shrinks to a status line.
		kind = compact.PersistentKind
	}

	// Best-effort persistence: fail-open to literal output in read-only sandboxes.
	presented := original
	passingWithStderr := false
	if stderrSeen && exitCode == 0 {
		_, passingWithStderr = compact.PassingSummary(original)
	}
	if open != nil && !passingWithStderr {
		if view, err := app.ProjectWithSemantic(open, *mode, *callID, kind, original, true, *router, SemanticProjection(context.Background(), *mode, *router)); err == nil {
			presented = view
		}
	}

	if capOut.live {
		// Already streamed verbatim.
		presented = original
	} else if _, err := io.WriteString(stdout, presented); err != nil {
		return false, err
	}
	folded = presented != original
	if exitCode != 0 {
		return folded, &ExitError{Code: exitCode, Err: runErr}
	}
	return folded, nil
}

// startError maps a failed start to shell-style codes: 127 not found, 126 not executable.
func startError(err error, stderr io.Writer) error {
	code := 1
	switch {
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		code = 127
	case errors.Is(err, fs.ErrPermission):
		code = 126
	default:
		return err
	}
	fmt.Fprintln(stderr, "hypercomp:", err)
	return &ExitError{Code: code, Err: err}
}
