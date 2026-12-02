// Package claudecli implements the Claude Code hook and the first-party Messages client.
package claudecli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"hypercompact/internal/claudeusage"
	"hypercompact/internal/messages"
	"hypercompact/internal/session"
)

const help = `hc-claude — reversible local compaction for Claude
  init --writer api|filter --model MODEL [--mode observe|compact]   print session ID
  run --model MODEL [--mode observe|compact] -- [Claude Code arguments]
  resume -- [Claude Code arguments]                                resume bound native session
  hook                                                             PostToolUse on stdin
  filter                                                           filter stdin in a filter session
  show ID [--lines FIRST:LAST]                                     recover original stdout
  request [--beta HEADER] [--cache auto|system] [--ttl 5m|1h]
          [--context summarize|threshold|clear] [--threshold N] [--min-clear N --exclude-tools A,B]
          [--defer-tools A,B] [--programmatic-tools C,D]                                          send Messages JSON from stdin
  profile MODEL                                                    show cache/model profile
  report                                                           read Messages JSON or SSE usage
  stats                                                             show active session counters
  doctor                                                           inspect local availability
Export HC_CLAUDE_SESSION after init. Compact mode stores eligible originals privately.
request requires your own ANTHROPIC_API_KEY and sends one billable request to api.anthropic.com.
`

func readBounded(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, messages.MaxBytes+1))
	if len(b) > messages.MaxBytes {
		return nil, errors.New("input exceeds inspection limit")
	}
	return b, err
}

func stateRoot() (string, error) {
	if root := os.Getenv("HC_CLAUDE_STATE_DIR"); root != "" {
		if !filepath.IsAbs(root) {
			return "", errors.New("HC_CLAUDE_STATE_DIR must be absolute")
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
	return filepath.Join(root, "hypercompact", "claude"), nil
}

func open() (*session.Store, error) {
	root, err := stateRoot()
	if err != nil {
		return nil, err
	}
	return session.Open(root, ".", os.Getenv("HC_CLAUDE_SESSION"), "")
}

type policy struct{ writer, mode, model, native string }

func (p policy) String() string {
	return strings.Join([]string{p.writer, p.mode, p.model, p.native}, "|")
}
func policyOf(s *session.Store) (policy, error) {
	v := strings.Split(s.Writer(), "|")
	if len(v) != 4 {
		return policy{}, errors.New("unknown session profile")
	}
	return policy{v[0], v[1], v[2], v[3]}, nil
}

var modelID = regexp.MustCompile(`^claude-[a-z0-9-]{1,64}$`)

func newSession(p policy) (string, error) {
	if p.writer != "hook" && p.writer != "api" && p.writer != "filter" {
		return "", errors.New("choose api or filter")
	}
	if p.mode != "compact" && p.mode != "observe" {
		return "", errors.New("unknown mode")
	}
	if !modelID.MatchString(p.model) {
		return "", errors.New("provide an explicit Claude API model ID")
	}
	if p.mode == "compact" {
		if _, err := claudeusage.Profile(p.model); err != nil {
			return "", errors.New("unknown model profile: use observe mode")
		}
	}
	root, err := stateRoot()
	if err != nil {
		return "", err
	}
	s, id, err := session.Create(root, ".", p.String())
	if err != nil {
		return "", err
	}
	return id, s.Close()
}
func uuid() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	x := hex.EncodeToString(b[:])
	return x[:8] + "-" + x[8:12] + "-" + x[12:16] + "-" + x[16:20] + "-" + x[20:], nil
}
func initialize(verb string, args []string, out io.Writer) error {
	f := flag.NewFlagSet(verb, flag.ContinueOnError)
	p := policy{}
	f.StringVar(&p.mode, "mode", "observe", "observe or compact")
	f.StringVar(&p.model, "model", "", "Claude model ID")
	if verb == "init" {
		f.StringVar(&p.writer, "writer", "api", "api or filter")
	} else {
		p.writer = "hook"
	}
	if err := f.Parse(args); err != nil {
		return err
	}
	if verb == "init" && (len(f.Args()) != 0 || p.writer == "hook") {
		return errors.New("use run for Claude Code")
	}
	if verb == "run" {
		if err := checkNativeArgs(f.Args()); err != nil {
			return err
		}
		native, err := uuid()
		if err != nil {
			return err
		}
		p.native = native
	}
	id, err := newSession(p)
	if err != nil {
		return err
	}
	if verb == "init" {
		_, err = fmt.Fprintln(out, id)
		return err
	}
	return launch(id, p, f.Args(), false)
}
func checkNativeArgs(args []string) error {
	for _, arg := range args {
		key, _, _ := strings.Cut(arg, "=")
		switch key {
		case "--session-id", "--resume", "-r", "--continue", "-c", "--fork-session", "--model", "--fallback-model", "--agent", "--settings", "--bare", "--remote", "--cloud", "--bg", "--environment":
			return fmt.Errorf("%s conflicts with the bound Claude session", key)
		}
	}
	return nil
}
func launch(id string, p policy, args []string, resume bool) error {
	if err := checkNativeArgs(args); err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	quoted := "'" + strings.ReplaceAll(bin, "'", "'\"'\"'") + "' hook"
	type entry struct {
		Type    string `json:"type"`
		Command string `json:"command"`
	}
	hooks := map[string]any{"hooks": map[string]any{"PostToolUse": []any{map[string]any{"matcher": "Bash", "hooks": []entry{{"command", quoted}}}}}}
	groups := hooks["hooks"].(map[string]any)
	for _, event := range []string{"PreCompact", "PostCompact"} {
		groups[event] = []any{map[string]any{"hooks": []entry{{"command", quoted}}}}
	}
	config, err := json.Marshal(hooks)
	if err != nil {
		return err
	}
	path, err := exec.LookPath("claude")
	if err != nil {
		return err
	}
	sessionFlag := "--session-id"
	if resume {
		sessionFlag = "--resume"
	}
	cmd := []string{path, sessionFlag, p.native, "--model", p.model, "--settings", string(config)}
	fmt.Fprintln(os.Stderr, "HC_CLAUDE_SESSION="+id)
	if err = os.Setenv("HC_CLAUDE_SESSION", id); err != nil {
		return err
	}
	if err = os.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		return err
	}
	return syscall.Exec(path, append(cmd, args...), os.Environ())
}
func noArgs(args []string) error {
	if len(args) != 0 {
		return errors.New("unexpected arguments")
	}
	return nil
}
func Run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		_, err := io.WriteString(out, help)
		return err
	}
	verb, args := args[0], args[1:]
	switch verb {
	case "init", "run":
		return initialize(verb, args, out)
	case "hook":
		if err := noArgs(args); err != nil {
			return err
		}
		return hook(in, out)
	case "profile":
		if len(args) != 1 {
			return errors.New("provide a Claude model ID")
		}
		v, err := claudeusage.Profile(args[0])
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(v)
	case "doctor":
		if err := noArgs(args); err != nil {
			return err
		}
		b, err := exec.CommandContext(ctx, "claude", "--version").Output()
		root, rootErr := stateRoot()
		if rootErr != nil {
			return rootErr
		}
		return json.NewEncoder(out).Encode(map[string]any{"claude_code": strings.TrimSpace(string(b)), "claude_available": err == nil, "api_key_present": os.Getenv("ANTHROPIC_API_KEY") != "", "state_directory": root})
	case "report":
		if err := noArgs(args); err != nil {
			return err
		}
		b, err := readBounded(in)
		if err != nil {
			return err
		}
		v, err := claudeusage.Report(b)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(v)
	case "resume", "request", "show", "filter", "stats":
	default:
		return errors.New("unknown command; see hc-claude help")
	}
	s, err := open()
	if err != nil {
		return err
	}
	defer s.Close()
	p, err := policyOf(s)
	if err != nil {
		return err
	}
	switch verb {
	case "resume":
		if p.writer != "hook" {
			return errors.New("native session required")
		}
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		if err = s.Close(); err != nil {
			return err
		}
		return launch(os.Getenv("HC_CLAUDE_SESSION"), p, args, true)
	case "stats":
		if err := noArgs(args); err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(s.Stats())
	case "show":
		return show(s, args, out)
	case "filter":
		if err = noArgs(args); err != nil {
			return err
		}
		if p.writer != "filter" {
			return errors.New("filter session required")
		}
		// Inputs above the candidate limit stream through without storing or rewriting them.
		const limit = 1 << 20
		b, e := io.ReadAll(io.LimitReader(in, limit+1))
		if e != nil {
			return e
		}
		if p.mode == "observe" || len(b) > limit {
			_, e = io.Copy(out, io.MultiReader(bytes.NewReader(b), in))
			return e
		}
		id, e := uuid()
		if e != nil {
			return e
		}
		v, e := s.Project(id, string(b))
		if e != nil {
			return e
		}
		_, e = io.WriteString(out, v)
		return e
	case "request":
		if p.writer != "api" {
			return errors.New("API session required")
		}
		f := flag.NewFlagSet("request", flag.ContinueOnError)
		beta := f.String("beta", "", "Anthropic beta header")
		var opts contextOptions
		f.StringVar(&opts.operation, "context", "", "native summarize, threshold or clear")
		f.IntVar(&opts.threshold, "threshold", 0, "trigger in input tokens")
		f.IntVar(&opts.minClear, "min-clear", 0, "minimum cleared tokens")
		f.StringVar(&opts.exclude, "exclude-tools", "", "comma-separated tools protected from clearing")
		deferred := f.String("defer-tools", "", "application tool names for native Tool Search")
		programmatic := f.String("programmatic-tools", "", "application tool names callable by the supplied native code_execution tool")
		cache := f.String("cache", "", "automatic (auto) or static system breakpoint (system)")
		ttl := f.String("ttl", "5m", "cache TTL")
		if err = f.Parse(args); err != nil {
			return err
		}
		if err = noArgs(f.Args()); err != nil {
			return err
		}
		key := os.Getenv("ANTHROPIC_API_KEY")
		if key == "" {
			return errors.New("ANTHROPIC_API_KEY is required")
		}
		b, err := readBounded(in)
		if err != nil {
			return err
		}
		b, err = messages.ConfigureTools(b, *deferred, *programmatic)
		if err != nil {
			return err
		}
		if *cache == "" && *ttl != "5m" {
			return errors.New("--ttl needs --cache")
		}
		b, err = messages.CacheRequest(b, *cache, *ttl)
		if err != nil {
			return err
		}
		b, newBeta, err := opts.apply(b, *beta)
		if err != nil {
			return err
		}
		return send(ctx, firstPartyClient(), "https://api.anthropic.com/v1/messages", key, newBeta, p, s, b, out)
	}
	return nil
}
func show(s *session.Store, args []string, out io.Writer) error {
	if len(args) != 1 && (len(args) != 3 || args[1] != "--lines") {
		return errors.New("use show ID [--lines FIRST:LAST]")
	}
	v, err := s.Show(args[0])
	if err != nil {
		return err
	}
	if len(args) == 3 {
		left, right, ok := strings.Cut(args[2], ":")
		a, ea := strconv.Atoi(left)
		b, eb := strconv.Atoi(right)
		lines := strings.SplitAfter(v, "\n")
		if lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		if !ok || ea != nil || eb != nil || a < 1 || b < a || b > len(lines) {
			return errors.New("invalid line range")
		}
		v = strings.Join(lines[a-1:b], "")
	}
	_, err = io.WriteString(out, v)
	return err
}
