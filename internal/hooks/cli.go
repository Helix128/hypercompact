package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"hypercompact/internal/session"
)

const help = `hc-hooks — official lifecycle hooks CLI for Claude Code, Codex CLI, and Antigravity (agy)

Usage:
  hc-hooks status [--scope user|project] [--dir PATH] [--json]
  hc-hooks install <claude|codex|agy|all> [--scope user|project] [--dir PATH] [--mode observe|compact]
  hc-hooks uninstall <claude|codex|agy|all> [--scope user|project] [--dir PATH]
  hc-hooks doctor [--json]
  hc-hooks show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude|codex|agy]
  hc-hooks stats [--session ID] [--agent claude|codex|agy]
  hc-hooks sessions [--agent claude|codex|agy] [--json]
  hc-hooks handle <claude|codex|agy> [--mode observe|compact]
  hc-hooks exec --agent <codex|agy> --session ID --call-id ID [--mode observe|compact] [--merge-stderr] -- CMD [ARGS...]
`

func validAgent(a string) bool {
	return a == "claude" || a == "codex" || a == "agy"
}

func stateRoot() (string, error) {
	if root := os.Getenv("HC_HOOKS_STATE_DIR"); root != "" {
		if !filepath.IsAbs(root) {
			return "", errors.New("HC_HOOKS_STATE_DIR must be absolute")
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
	return filepath.Join(root, "hypercompact", "hooks"), nil
}

func stateRootForAgent(agent string) (string, error) {
	if !validAgent(agent) {
		return "", fmt.Errorf("unknown agent %q", agent)
	}
	root, err := stateRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, agent), nil
}

func Run(_ context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		_, err := io.WriteString(out, help)
		return err
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "status":
		return statusCmd(rest, out)
	case "install":
		return installCmd(rest, out)
	case "uninstall":
		return uninstallCmd(rest, out)
	case "doctor":
		return doctorCmd(rest, out)
	case "handle":
		return handleCmd(rest, in, out)
	case "exec":
		return Exec(rest, out, errOut)
	case "show":
		return showCmd(rest, out)
	case "stats":
		return statsCmd(rest, out)
	case "sessions":
		return sessionsCmd(rest, out)
	default:
		return fmt.Errorf("unknown command %q; see hc-hooks --help", verb)
	}
}

func expandTargets(target string) ([]string, error) {
	if target == "all" {
		return []string{"claude", "codex", "agy"}, nil
	}
	if validAgent(target) {
		return []string{target}, nil
	}
	return nil, fmt.Errorf("target must be claude, codex, agy, or all (got %q)", target)
}

func statusCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("status", flag.ContinueOnError)
	scope := f.String("scope", "user", "user or project")
	dir := f.String("dir", ".", "project directory when --scope project")
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	list, err := InspectStatus(*scope, *dir)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(list)
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "AGENT\tCLI\tINSTALLED\tMODE\tHOOK SURFACE\tCONFIG")
	for _, st := range list {
		cli := "missing"
		if st.BinaryFound {
			cli = st.Version
			if cli == "" {
				cli = "found"
			}
		}
		inst := "no"
		mode := "-"
		if st.Installed {
			inst = "yes"
			mode = st.Mode
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", st.Agent, cli, inst, mode, st.HookSurface, st.ConfigPath)
	}
	return tw.Flush()
}

func parseTargetAndFlags(args []string) (target string, flagArgs []string, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") && target == "" {
			target = arg
			continue
		}
		flagArgs = append(flagArgs, arg)
	}
	if target == "" {
		return "", nil, errors.New("specify target: claude, codex, agy, or all")
	}
	return target, flagArgs, nil
}

func installCmd(args []string, out io.Writer) error {
	target, flagArgs, err := parseTargetAndFlags(args)
	if err != nil {
		return err
	}
	f := flag.NewFlagSet("install", flag.ContinueOnError)
	scope := f.String("scope", "user", "user or project")
	dir := f.String("dir", ".", "project directory when --scope project")
	mode := f.String("mode", "compact", "observe or compact")
	if err := f.Parse(flagArgs); err != nil {
		return err
	}
	targets, err := expandTargets(target)
	if err != nil {
		return err
	}
	selfBin, err := os.Executable()
	if err != nil {
		return err
	}
	for _, a := range targets {
		path, err := Install(a, *scope, *dir, *mode, selfBin)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "installed %s (%s, mode=%s): %s\n", a, *scope, *mode, path)
	}
	return nil
}

func uninstallCmd(args []string, out io.Writer) error {
	target, flagArgs, err := parseTargetAndFlags(args)
	if err != nil {
		return err
	}
	f := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	scope := f.String("scope", "user", "user or project")
	dir := f.String("dir", ".", "project directory when --scope project")
	if err := f.Parse(flagArgs); err != nil {
		return err
	}
	targets, err := expandTargets(target)
	if err != nil {
		return err
	}
	for _, a := range targets {
		path, err := Uninstall(a, *scope, *dir)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "uninstalled %s (%s): %s\n", a, *scope, path)
	}
	return nil
}

func doctorCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	root, err := stateRoot()
	if err != nil {
		return err
	}
	userSt, err := InspectStatus("user", ".")
	if err != nil {
		return err
	}
	payload := map[string]any{
		"state_directory": root,
		"agents":          userSt,
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(payload)
	}
	fmt.Fprintf(out, "State directory: %s\n", root)
	for _, st := range userSt {
		state := "not installed"
		if st.Installed {
			state = "installed (" + st.Mode + ")"
		}
		fmt.Fprintf(out, "- %-6s | cli=%v (%s) | hooks=%s | surface=%s\n", st.Agent, st.BinaryFound, st.Version, state, st.HookSurface)
	}
	return nil
}

func handleCmd(args []string, in io.Reader, out io.Writer) error {
	target, flagArgs, err := parseTargetAndFlags(args)
	if err != nil || !validAgent(target) {
		return errors.New("usage: hc-hooks handle <claude|codex|agy> [--mode observe|compact]")
	}
	f := flag.NewFlagSet("handle", flag.ContinueOnError)
	mode := f.String("mode", "compact", "observe or compact")
	if err := f.Parse(flagArgs); err != nil {
		return err
	}
	if *mode != "observe" && *mode != "compact" {
		return errors.New("mode must be observe or compact")
	}
	selfBin, err := os.Executable()
	if err != nil {
		return err
	}
	switch target {
	case "claude":
		return HandleClaude(*mode, in, out)
	case "codex":
		return HandleCodex(selfBin, *mode, in, out)
	case "agy":
		return HandleAgy(selfBin, *mode, in, out)
	}
	return nil
}

func showCmd(args []string, out io.Writer) error {
	var refID, linesSpec, sessID, agent string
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
		case arg == "--agent":
			if i+1 >= len(args) {
				return errors.New("--agent requires a value")
			}
			agent = args[i+1]
			i++
		case strings.HasPrefix(arg, "--agent="):
			agent = strings.TrimPrefix(arg, "--agent=")
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown flag %q", arg)
		case refID == "":
			refID = arg
		default:
			return errors.New("usage: hc-hooks show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude|codex|agy]")
		}
	}
	if refID == "" {
		return errors.New("usage: hc-hooks show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude|codex|agy]")
	}
	agents := []string{"claude", "codex", "agy"}
	if agent != "" {
		if !validAgent(agent) {
			return fmt.Errorf("unknown agent %q", agent)
		}
		agents = []string{agent}
	}
	var text string
	var found bool
	for _, a := range agents {
		root, err := stateRootForAgent(a)
		if err != nil {
			continue
		}
		if sessID != "" {
			s, err := session.OpenReadOnly(root, ".", sessID)
			if err != nil {
				continue
			}
			v, err := s.Show(refID)
			_ = s.Close()
			if err == nil {
				text = v
				found = true
				break
			}
		} else if v, _, err := session.FindByRef(root, ".", refID); err == nil {
			text = v
			found = true
			break
		}
	}
	if !found {
		return errors.New("reference unavailable")
	}
	if linesSpec != "" {
		var err error
		text, err = session.SliceLines(text, linesSpec)
		if err != nil {
			return err
		}
	}
	_, err := io.WriteString(out, text)
	return err
}

func statsCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("stats", flag.ContinueOnError)
	sessID := f.String("session", "", "session ID")
	agent := f.String("agent", "", "claude, codex, or agy")
	if err := f.Parse(args); err != nil {
		return err
	}
	agents := []string{"claude", "codex", "agy"}
	if *agent != "" {
		if !validAgent(*agent) {
			return fmt.Errorf("unknown agent %q", *agent)
		}
		agents = []string{*agent}
	}
	if *sessID != "" {
		for _, a := range agents {
			root, err := stateRootForAgent(a)
			if err != nil {
				continue
			}
			s, err := session.OpenReadOnly(root, ".", *sessID)
			if err != nil {
				continue
			}
			st := s.Stats()
			_ = s.Close()
			return json.NewEncoder(out).Encode(st)
		}
		return errors.New("session unavailable")
	}
	var agg session.Stats
	var matched int
	for _, a := range agents {
		root, err := stateRootForAgent(a)
		if err != nil {
			continue
		}
		list, err := session.ListSessions(root, ".")
		if err != nil {
			continue
		}
		for _, item := range list {
			matched++
			agg.HookEligible += item.Stats.HookEligible
			agg.HookChanged += item.Stats.HookChanged
			agg.BeforeBytes += item.Stats.BeforeBytes
			agg.AfterBytes += item.Stats.AfterBytes
			agg.PreCompact += item.Stats.PreCompact
			agg.PostCompact += item.Stats.PostCompact
		}
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"sessions": matched,
		"stats":    agg,
	})
}

func sessionsCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("sessions", flag.ContinueOnError)
	agent := f.String("agent", "", "claude, codex, or agy")
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	agents := []string{"claude", "codex", "agy"}
	if *agent != "" {
		if !validAgent(*agent) {
			return fmt.Errorf("unknown agent %q", *agent)
		}
		agents = []string{*agent}
	}
	type row struct {
		Agent string `json:"agent"`
		session.SessionSummary
	}
	var all []row
	for _, a := range agents {
		root, err := stateRootForAgent(a)
		if err != nil {
			continue
		}
		list, err := session.ListSessions(root, ".")
		if err != nil {
			continue
		}
		for _, item := range list {
			all = append(all, row{Agent: a, SessionSummary: item})
		}
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(all)
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "AGENT\tSESSION\tWRITER\tELIGIBLE\tCHANGED\tBEFORE\tAFTER")
	for _, r := range all {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%d\t%d\n",
			r.Agent, r.ID, r.Writer, r.Stats.HookEligible, r.Stats.HookChanged, r.Stats.BeforeBytes, r.Stats.AfterBytes)
	}
	return tw.Flush()
}
