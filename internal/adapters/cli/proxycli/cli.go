package proxycli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"hypercompact/internal/adapters/cli/evidencecli"
	"hypercompact/internal/adapters/httpproxy"
	"hypercompact/internal/adapters/protocol/responses"
	session "hypercompact/internal/adapters/storage/fs"
	"hypercompact/internal/domain/compact"
)

const help = `hypercomp codex / hypercomp proxy — reversible local compaction relay for Codex CLI
  run codex [--profile native|api] [--mode observe|compact] [--model MODEL]
            [--session ID] [--upstream URL] [--api-key-env VAR] [--router] [--] [codex args...]
  show ID [--lines FIRST:LAST] [--session SESSION_ID]     recover original output
  search|around ID [--session SESSION_ID] [options] [--] [QUERY]
  facts ID [--session SESSION_ID]                         describe original output
  stats [--session SESSION_ID]                            show session counters
  report [--session SESSION_ID]                           report session or stdin Responses usage
  doctor [codex]                                          inspect Codex CLI, auth, and hook support
`

// ExitError propagates the exact child exit status from the proxy runner.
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

func stateRoot() (string, error) {
	if root := os.Getenv("HC_CODEX_STATE_DIR"); root != "" {
		if !filepath.IsAbs(root) {
			return "", errors.New("HC_CODEX_STATE_DIR must be absolute")
		}
		return root, nil
	}
	root := os.Getenv("XDG_STATE_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(root, "hypercompact", "codex"), nil
}

func policyString(profile, mode, model string) string {
	return strings.Join([]string{"codex", profile, mode, model}, "|")
}

func Run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		_, err := io.WriteString(out, help)
		return err
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "run":
		return runCmd(ctx, rest)
	case "show":
		return showCmd(rest, out)
	case "search", "around", "facts":
		return evidencecli.Run(verb, rest, out, false, func(ref, sid, _ string) (string, error) {
			return readOriginal(ref, sid)
		})
	case "stats":
		return statsCmd(rest, out)
	case "report":
		return reportCmd(rest, in, out)
	case "doctor":
		return doctorCmd(ctx, rest, out)
	default:
		return fmt.Errorf("unknown command %q; see hypercomp proxy --help", verb)
	}
}

func runCmd(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] != "codex" {
		return errors.New("usage: hypercomp proxy run codex [options] [--] [codex args...]")
	}
	args = args[1:]
	f := flag.NewFlagSet("run codex", flag.ContinueOnError)
	profile := f.String("profile", "native", "native or api")
	mode := f.String("mode", "", "observe or compact (requires --profile api)")
	model := f.String("model", "", "optional pinned model ID")
	sessID := f.String("session", "", "resume existing hypercomp codex session ID")
	upstream := f.String("upstream", httpproxy.DefaultUpstream, "upstream Responses API base URL")
	apiKeyEnv := f.String("api-key-env", "OPENAI_API_KEY", "environment variable holding the upstream API key")
	router := f.Bool("router", os.Getenv("HC_ROUTER") == "1", "opt into cost-aware context router (experimental)")
	if err := f.Parse(args); err != nil {
		return err
	}
	codexArgs := f.Args()
	codexBin, err := exec.LookPath("codex")
	if err != nil {
		return errors.New("codex CLI is not installed or not on PATH")
	}

	switch *profile {
	case "native":
		if *mode != "" {
			return errors.New("--mode requires --profile api; native Codex sessions use official connection and auth, and Codex CLI hooks do not support replacing shell tool outputs")
		}
		if *sessID != "" {
			return errors.New("--session requires --profile api")
		}
		return syscall.Exec(codexBin, append([]string{codexBin}, codexArgs...), os.Environ())
	case "api":
		if *mode == "" {
			*mode = "observe"
		}
		if *mode != "observe" && *mode != "compact" {
			return errors.New("--mode must be observe or compact")
		}
	default:
		return errors.New("--profile must be native or api")
	}

	if err := checkConflictingCodexArgs(codexArgs); err != nil {
		return err
	}
	apiKey := os.Getenv(*apiKeyEnv)
	if apiKey == "" {
		return fmt.Errorf("%s is required for --profile api", *apiKeyEnv)
	}
	root, err := stateRoot()
	if err != nil {
		return err
	}
	pol := policyString(*profile, *mode, *model)
	var store *session.Store
	id := *sessID
	if id == "" {
		store, id, err = session.CreateWithRecover(root, ".", pol, "hypercomp codex show")
	} else {
		store, err = session.Open(root, ".", id, pol)
	}
	if err != nil {
		return err
	}
	defer store.Close()
	store.UseShortRefs()

	relay, err := httpproxy.NewRelay(httpproxy.RelayConfig{
		UpstreamURL: *upstream,
		APIKey:      apiKey,
		Mode:        *mode,
		Model:       *model,
		Router:      *router,
		Store:       store,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = relay.Shutdown(shutCtx)
	}()

	fmt.Fprintln(os.Stderr, "HC_CODEX_SESSION="+id)

	var fullArgs []string
	if *model != "" {
		fullArgs = append(fullArgs, "-m", *model)
	}
	fullArgs = append(fullArgs,
		"-c", `model_provider="hc_proxy"`,
		"-c", `model_providers.hc_proxy.name="Hypercompact local relay"`,
		"-c", fmt.Sprintf(`model_providers.hc_proxy.base_url=%q`, relay.BaseURL()),
		"-c", `model_providers.hc_proxy.env_key="HC_CODEX_RELAY_TOKEN"`,
		"-c", `model_providers.hc_proxy.wire_api="responses"`,
		"-c", "model_providers.hc_proxy.requires_openai_auth=false",
		"-c", "model_providers.hc_proxy.supports_websockets=false",
	)
	fullArgs = append(fullArgs, codexArgs...)

	cmd := exec.Command(codexBin, fullArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = childEnv(*apiKeyEnv, relay.LocalToken(), id)

	if err := cmd.Start(); err != nil {
		return err
	}

	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGWINCH)
	defer signal.Stop(sigCh)

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var waitErr error
	for {
		select {
		case <-ctx.Done():
			_ = cmd.Process.Signal(syscall.SIGTERM)
			waitErr = <-done
			goto finished
		case sig := <-sigCh:
			_ = cmd.Process.Signal(sig)
		case waitErr = <-done:
			goto finished
		}
	}

finished:
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			return &ExitError{Code: exitErr.ExitCode(), Err: waitErr}
		}
		return waitErr
	}
	return nil
}

func isModelProviderOverride(val string) bool {
	key, _, _ := strings.Cut(val, "=")
	key = strings.TrimSpace(key)
	switch key {
	case "model_provider",
		"model_providers.hc_proxy.base_url",
		"model_providers.hc_proxy.env_key",
		"model_providers.hc_proxy.wire_api",
		"model_providers.hc_proxy.requires_openai_auth",
		"model_providers.hc_proxy.supports_websockets":
		return true
	}
	return false
}

func checkConflictingCodexArgs(args []string) error {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if arg == "--oss" || arg == "--local-provider" || strings.HasPrefix(arg, "--local-provider=") {
			return fmt.Errorf("%s conflicts with --profile api", arg)
		}
		if arg == "-c" || arg == "--config" {
			if i+1 < len(args) && isModelProviderOverride(args[i+1]) {
				return errors.New("model_provider override conflicts with --profile api")
			}
		}
		if val, ok := strings.CutPrefix(arg, "-c="); ok && isModelProviderOverride(val) {
			return errors.New("model_provider override conflicts with --profile api")
		}
		if val, ok := strings.CutPrefix(arg, "--config="); ok && isModelProviderOverride(val) {
			return errors.New("model_provider override conflicts with --profile api")
		}
	}
	return nil
}

func childEnv(apiKeyEnv, localToken, sessionID string) []string {
	selfBin, _ := os.Executable()
	selfDir := ""
	if selfBin != "" {
		selfDir = filepath.Dir(selfBin)
	}
	var env []string
	var pathVal string
	for _, entry := range os.Environ() {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if k == apiKeyEnv || k == "HC_CODEX_RELAY_TOKEN" || k == "HC_CODEX_SESSION" {
			continue
		}
		if k == "PATH" {
			pathVal = v
			continue
		}
		env = append(env, entry)
	}
	if selfDir != "" {
		if pathVal != "" {
			pathVal = selfDir + string(os.PathListSeparator) + pathVal
		} else {
			pathVal = selfDir
		}
	}
	env = append(env, "PATH="+pathVal, "HC_CODEX_RELAY_TOKEN="+localToken, "HC_CODEX_SESSION="+sessionID)
	return env
}

func openSessionFlag(sessFlag string) (*session.Store, string, error) {
	id := sessFlag
	if id == "" {
		id = os.Getenv("HC_CODEX_SESSION")
	}
	if id == "" {
		return nil, "", errors.New("HC_CODEX_SESSION or --session is required")
	}
	root, err := stateRoot()
	if err != nil {
		return nil, "", err
	}
	s, err := session.OpenReadOnly(root, ".", id)
	if err != nil {
		return nil, "", err
	}
	return s, id, nil
}

func showCmd(args []string, out io.Writer) error {
	var linesSpec, sessID, id string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--lines":
			if i+1 >= len(args) {
				return errors.New("--lines requires a value")
			}
			linesSpec = args[i+1]
			i++
		case strings.HasPrefix(arg, "--lines="):
			linesSpec = strings.TrimPrefix(arg, "--lines=")
		case arg == "--session":
			if i+1 >= len(args) {
				return errors.New("--session requires a value")
			}
			sessID = args[i+1]
			i++
		case strings.HasPrefix(arg, "--session="):
			sessID = strings.TrimPrefix(arg, "--session=")
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown flag %q", arg)
		case id == "":
			id = arg
		default:
			return errors.New("usage: hypercomp codex show ID [--lines FIRST:LAST] [--session SESSION_ID]")
		}
	}
	if id == "" {
		return errors.New("usage: hypercomp codex show ID [--lines FIRST:LAST] [--session SESSION_ID]")
	}
	v, err := readOriginal(id, sessID)
	if err != nil {
		return err
	}
	if linesSpec != "" {
		v, err = compact.SliceLines(v, linesSpec)
		if err != nil {
			return err
		}
	}
	_, err = io.WriteString(out, v)
	return err
}

func readOriginal(id, sessID string) (string, error) {
	s, _, err := openSessionFlag(sessID)
	if err != nil {
		return "", err
	}
	defer s.Close()
	return s.Show(id)
}

func statsCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("stats", flag.ContinueOnError)
	sessID := f.String("session", "", "session ID (defaults to HC_CODEX_SESSION)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if len(f.Args()) != 0 {
		return errors.New("usage: hypercomp codex stats [--session SESSION_ID]")
	}
	s, _, err := openSessionFlag(*sessID)
	if err != nil {
		return err
	}
	defer s.Close()
	return json.NewEncoder(out).Encode(s.Stats())
}

func reportCmd(args []string, in io.Reader, out io.Writer) error {
	f := flag.NewFlagSet("report", flag.ContinueOnError)
	sessID := f.String("session", "", "session ID to report")
	if err := f.Parse(args); err != nil {
		return err
	}
	if len(f.Args()) == 1 && *sessID == "" {
		*sessID = f.Args()[0]
	} else if len(f.Args()) != 0 {
		return errors.New("usage: hypercomp codex report [--session SESSION_ID]")
	}
	if *sessID != "" || os.Getenv("HC_CODEX_SESSION") != "" {
		s, id, err := openSessionFlag(*sessID)
		if err != nil {
			return err
		}
		defer s.Close()
		return json.NewEncoder(out).Encode(map[string]any{
			"session": id,
			"writer":  s.Writer(),
			"stats":   s.Stats(),
		})
	}
	b, err := io.ReadAll(io.LimitReader(in, responses.MaxBytes+1))
	if err != nil {
		return err
	}
	if len(b) > responses.MaxBytes {
		return errors.New("input exceeds inspection limit")
	}
	parsed, err := responses.ParseResponse(b)
	if err != nil {
		return err
	}
	if parsed.ResponseID == "" && parsed.Model == "" && parsed.Status == "" && !parsed.UsagePresent {
		return errors.New("input is not a Responses API response")
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"provider":      "openai_responses",
		"response_id":   parsed.ResponseID,
		"model":         parsed.Model,
		"status":        parsed.Status,
		"partial":       parsed.Partial,
		"usage_present": parsed.UsagePresent,
		"usage":         parsed.Usage,
	})
}

func doctorCmd(ctx context.Context, args []string, out io.Writer) error {
	if len(args) > 1 || (len(args) == 1 && args[0] != "codex") {
		return errors.New("usage: hypercomp codex doctor")
	}
	b, err := exec.CommandContext(ctx, "codex", "--version").Output()
	root, rootErr := stateRoot()
	if rootErr != nil {
		return rootErr
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"codex_cli":                     strings.TrimSpace(string(b)),
		"codex_available":               err == nil,
		"openai_api_key_present":        os.Getenv("OPENAI_API_KEY") != "",
		"state_directory":               root,
		"post_tool_use_shell_rewriting": false,
		"supported_profiles":            []string{"native", "api"},
	})
}
