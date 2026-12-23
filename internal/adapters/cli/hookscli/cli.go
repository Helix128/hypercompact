package hookscli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"hypercompact/internal/adapters/cli/evidencecli"
	"hypercompact/internal/adapters/hookenv"
	"hypercompact/internal/adapters/installer"
	"hypercompact/internal/adapters/protocol/agy"
	"hypercompact/internal/adapters/protocol/claude"
	"hypercompact/internal/adapters/protocol/codex"
	"hypercompact/internal/adapters/protocol/opencode"
	"hypercompact/internal/adapters/runner"
	session "hypercompact/internal/adapters/storage/fs"
	app "hypercompact/internal/application/hooks"
	"hypercompact/internal/domain/compact"
	"hypercompact/internal/domain/policy"
)

const help = `hypercomp hooks — official lifecycle hooks CLI for Claude Code, Codex CLI, Antigravity (agy), and OpenCode

Usage:
  hypercomp status [--scope user|project] [--dir PATH] [--json]
  hypercomp install [claude|codex|agy|opencode|all] [--scope user|project] [--dir PATH] [--mode observe|compact] [--skill] [--tui] [--in-settings]
      Claude Code gets a plugin folder of its own when it lists it; --in-settings edits its settings files instead.
      Without --mode, the installed mode is kept.
  hypercomp uninstall <claude|codex|agy|opencode|all> [--scope user|project] [--dir PATH]
      Removes the setup of one client, or of Claude Code, Codex CLI, Antigravity, and OpenCode.
  hypercomp uninstall [all] [-y|--yes] [--purge]
      Also deletes hypercomp. Stored outputs and statistics are kept unless you add --purge.
  hypercomp doctor [--json]
  hypercomp show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude|codex|agy|opencode] [--dir PATH]
  hypercomp search <REF_ID> [--dir PATH] [--regex|--related] [--kind diagnostics|paths|symbols] [--limit N] [--after LINE] [--] [QUERY]
  hypercomp around <REF_ID> [--dir PATH] [--context N] [search options] [--] [QUERY]
  hypercomp facts <REF_ID> [--dir PATH] [--session ID] [--agent claude|codex|agy|opencode]
  hypercomp stats [--session ID] [--agent claude|codex|agy|opencode] [--dir PATH]
  hypercomp sessions [--agent claude|codex|agy|opencode] [--dir PATH] [--json]
  hypercomp handle <claude|codex|agy|opencode> [--mode observe|compact] [--router]
  hypercomp exec --agent <codex|agy> --session ID --call-id ID [--mode observe|compact] [--merge-stderr] [--router] -- CMD [ARGS...]
  hypercomp skills <sync|list|search|tree|open|mcp|vault|unvault> ...
  hypercomp update [--version TAG | channel stable|nightly] [--dir PATH] [--dry-run]
`

func Run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		_, err := io.WriteString(out, help)
		return err
	}
	verb, rest := args[0], args[1:]
	if wantsHelp(verb, rest) {
		_, err := io.WriteString(out, help)
		return err
	}
	err := dispatch(ctx, verb, rest, in, out, errOut)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}

// wantsHelp reports whether a subcommand was asked for help. Arguments after
// "--" belong to the command (search query, exec payload) and are ignored.
func wantsHelp(verb string, rest []string) bool {
	switch verb {
	case "status", "install", "uninstall", "doctor", "show", "search", "around", "facts", "stats", "sessions", "handle", "exec":
	default:
		return false
	}
	for _, a := range rest {
		if a == "--" {
			return false
		}
		if a == "--help" || a == "-h" {
			return true
		}
		if verb == "exec" {
			return false // only a leading --help; later words are the command
		}
	}
	return false
}

func dispatch(ctx context.Context, verb string, rest []string, in io.Reader, out, errOut io.Writer) error {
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
		return handleCmd(ctx, rest, in, out)
	case "exec":
		return execWithExitNote(rest, out, errOut)
	case "show":
		return showCmd(rest, out)
	case "search", "around", "facts":
		return evidencecli.RunWithDir(verb, rest, out, true, readWorkspaceOriginal)
	case "stats":
		return statsCmd(rest, out)
	case "sessions":
		return sessionsCmd(rest, out)
	case "skills":
		return skillsCmd(ctx, rest, in, out)
	case "update":
		return updateCmd(ctx, rest, out, errOut)
	default:
		fmt.Fprintf(errOut, "hypercomp: unknown command %q; see hypercomp --help\n", verb)
		return &runner.ExitError{Code: 2}
	}
}

// executable names the program that installed hooks will run.
var executable = os.Executable

var errMissingTarget = errors.New("specify target: claude, codex, agy, opencode, or all")

func expandTargets(target string) ([]string, error) {
	if target == "all" {
		return slices.Clone(policy.Agents), nil
	}
	if policy.ValidAgent(target) {
		return []string{target}, nil
	}
	return nil, fmt.Errorf("unknown target %q: must be claude, codex, agy, opencode, or all", target)
}

func statusCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("status", flag.ContinueOnError)
	scope := f.String("scope", "user", "user or project")
	dir := f.String("dir", ".", "project directory when --scope project")
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	list, err := installer.InspectStatus(*scope, *dir)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(list)
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "AGENT\tCLI\tINSTALLED\tMCP\tMODE\tHOOK SURFACE\tCONFIG")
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
		mcpSt := "no"
		if st.MCPInstalled {
			mcpSt = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", st.Agent, cli, inst, mcpSt, mode, st.HookSurface, st.ConfigPath)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	writeDisabled(out, list)
	return nil
}

// writeDisabled says which installed plugins the user's settings turn off.
func writeDisabled(out io.Writer, list []installer.AgentStatus) {
	for _, st := range list {
		if st.DisabledIn != "" {
			fmt.Fprintf(out, "%s: the plugin is disabled by hypercompact@skills-dir in %s\n", st.Agent, st.DisabledIn)
		}
	}
}

func writeNotes(out io.Writer, agent, scope, dir string) {
	for _, note := range installer.Notes(agent, scope, dir) {
		fmt.Fprintf(out, "%s: %s\n", agent, note)
	}
}

func parseTargetAndFlags(args []string) (target string, flagArgs []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") && target == "" {
			target = arg
			continue
		}
		flagArgs = append(flagArgs, arg)
		// A value-taking flag keeps its value out of the target slot.
		if (arg == "--scope" || arg == "--dir" || arg == "--mode") && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	return target, flagArgs
}

func installCmd(args []string, out io.Writer) error {
	target, flagArgs := parseTargetAndFlags(args)
	f := flag.NewFlagSet("install", flag.ContinueOnError)
	scope := f.String("scope", "user", "user or project")
	dir := f.String("dir", ".", "project directory when --scope project")
	mode := f.String("mode", "", "observe or compact; default: keep the installed one")
	withSkill := f.Bool("skill", false, "also install the Hypercompact SKILL.md for target agents")
	useTUI := f.Bool("tui", false, "launch interactive installer TUI")
	inSettings := f.Bool("in-settings", false, "add entries to Claude Code's settings files instead of a plugin folder")
	if err := f.Parse(flagArgs); err != nil {
		return err
	}
	if target == "" {
		if *useTUI || (isTerminal(os.Stdin) && isTerminal(os.Stdout)) {
			return runInstallTUI(*scope, *dir, *mode, *inSettings, out)
		}
		return errMissingTarget
	}
	if *useTUI {
		return runInstallTUI(*scope, *dir, *mode, *inSettings, out)
	}
	targets, err := expandTargets(target)
	if err != nil {
		return err
	}
	selfBin, err := executable()
	if err != nil {
		return err
	}
	for _, a := range targets {
		mode := *mode
		if mode == "" {
			mode = installer.InstalledMode(a, *scope, *dir)
		}
		path, err := installer.Install(a, *scope, *dir, mode, selfBin, *inSettings)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "installed %s (%s, mode=%s): %s\n", a, *scope, mode, path)
		if note := installer.InstallNote(a, *scope, *inSettings); note != "" {
			fmt.Fprintf(out, "%s: %s\n", a, note)
		}
		writeNotes(out, a, *scope, *dir)
		if *withSkill {
			skillPath, err := installer.InstallSkill(a, *scope, *dir)
			if err != nil {
				return err
			}
			if skillPath == "" {
				fmt.Fprintf(out, "%s: the skill was not written, the skills folder is a link or cannot be written to\n", a)
			} else {
				fmt.Fprintf(out, "installed %s skill (%s): %s\n", a, *scope, skillPath)
			}
		}
	}
	return nil
}

var clientNames = map[string]string{"claude": "Claude Code", "codex": "Codex CLI", "agy": "Antigravity", "opencode": "OpenCode"}

func uninstallCmd(args []string, out io.Writer) error {
	target, flagArgs := parseTargetAndFlags(args)
	if target == "" {
		return errMissingTarget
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
	// One client that cannot be removed does not stop the others.
	var failed bool
	for _, a := range targets {
		path, err := installer.Uninstall(a, *scope, *dir)
		writeNotes(out, a, *scope, *dir)
		// The skill sits in the same folder and may fail for the same reason.
		if skillErr := installer.UninstallSkill(a, *scope, *dir); err == nil || skillErr != nil && !strings.Contains(err.Error(), skillErr.Error()) {
			err = errors.Join(err, skillErr)
		}
		if err != nil {
			failed = true
			fmt.Fprintf(out, "Could not remove the %s setup: %v\n", clientNames[a], err)
			continue
		}
		fmt.Fprintf(out, "uninstalled %s (%s): %s\n", a, *scope, path)
	}
	if failed {
		return &runner.ExitError{Code: 1}
	}
	return nil
}

func doctorCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	root, err := hookenv.StateRoot()
	if err != nil {
		return err
	}
	userSt, err := installer.InspectStatus("user", ".")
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
		fmt.Fprintf(out, "- %-8s | cli=%v (%s) | hooks=%s | surface=%s\n", st.Agent, st.BinaryFound, st.Version, state, st.HookSurface)
	}
	writeDisabled(out, userSt)
	return nil
}

func handleCmd(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	target, flagArgs := parseTargetAndFlags(args)
	if target == "" || !policy.ValidAgent(target) {
		return errors.New("usage: hypercomp handle <claude|codex|agy|opencode> [--mode observe|compact] [--router]")
	}
	f := flag.NewFlagSet("handle", flag.ContinueOnError)
	mode := f.String("mode", "compact", "observe or compact")
	router := f.Bool("router", os.Getenv("HC_ROUTER") == "1", "opt into cost-aware context router (experimental)")
	if err := f.Parse(flagArgs); err != nil {
		return err
	}
	if !policy.ValidMode(*mode) {
		return errors.New("--mode must be observe or compact")
	}
	selfBin, err := os.Executable()
	if err != nil {
		return err
	}
	// A plugin's hook is not deduplicated against the same one in settings.
	if target == "claude" && os.Getenv("CLAUDE_PLUGIN_ROOT") != "" {
		body, err := hookenv.ReadBounded(in)
		if err == nil && installer.PluginHookShadowed(body) {
			return nil
		}
		in = io.MultiReader(bytes.NewReader(body), in)
	}
	switch target {
	case "claude":
		return claude.HandleWithSemantic(selfBin, *mode, *router, runner.SemanticProjection(ctx, *mode, *router), in, out)
	case "codex":
		return codex.Handle(selfBin, *mode, in, out)
	case "agy":
		return agy.Handle(selfBin, *mode, in, out)
	case "opencode":
		return opencode.HandleWithSemantic(selfBin, *mode, *router, runner.SemanticProjection(ctx, *mode, *router), in, out)
	}
	return nil
}

// foldWatch notes how the output ended (whether it was folded comes from the runner).
type foldWatch struct {
	w    io.Writer
	last byte
}

func (f *foldWatch) Write(p []byte) (int, error) {
	if len(p) > 0 {
		f.last = p[len(p)-1]
	}
	return f.w.Write(p)
}

// execWithExitNote runs hc-hooks exec and, when the output was folded, appends
// a non-zero exit-code marker so a killed or failed run is not read as complete.
func execWithExitNote(args []string, out, errOut io.Writer) error {
	w := &foldWatch{w: out}
	folded, err := runner.ExecReport(args, w, errOut)
	code := 0
	var exitErr *runner.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.Code
	} else if err != nil {
		return err
	}
	if !folded || code == 0 {
		return err
	}
	note := compact.ExitNote(code)
	if w.last != '\n' {
		note = "\n" + note
	}
	if _, werr := io.WriteString(out, note); werr != nil && err == nil {
		return werr
	}
	return err
}

func showCmd(args []string, out io.Writer) error {
	var refID, linesSpec, sessID, agent string
	dir := "."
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
		case arg == "--dir":
			if i+1 >= len(args) {
				return errors.New("--dir requires a value")
			}
			dir = args[i+1]
			i++
		case strings.HasPrefix(arg, "--dir="):
			dir = strings.TrimPrefix(arg, "--dir=")
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown flag %q", arg)
		case refID == "":
			refID = arg
		default:
			return errors.New("usage: hypercomp show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude|codex|agy|opencode] [--dir PATH]")
		}
	}
	if dir == "" {
		return errors.New("--dir requires a value")
	}
	if refID == "" {
		return errors.New("usage: hypercomp show <REF_ID> [--lines FIRST:LAST] [--session ID] [--agent claude|codex|agy|opencode] [--dir PATH]")
	}
	text, err := readWorkspaceOriginal(dir, refID, sessID, agent)
	if err != nil {
		return err
	}
	if linesSpec != "" {
		var err error
		text, err = compact.SliceLines(text, linesSpec)
		if err != nil {
			return err
		}
	}
	_, err = io.WriteString(out, text)
	return err
}

func readWorkspaceOriginal(workspace, refID, sessID, agent string) (string, error) {
	agents := slices.Clone(policy.Agents)
	if agent != "" {
		if !policy.ValidAgent(agent) {
			return "", fmt.Errorf("unknown agent %q", agent)
		}
		agents = []string{agent}
	}
	return app.Show(agents, refID, sessID, func(a, ref, sid string) (string, error) {
		root, err := hookenv.StateRootForAgent(a)
		if err != nil {
			return "", err
		}
		if sid == "" {
			text, _, err := session.FindByRef(root, workspace, ref)
			return text, err
		}
		s, err := session.OpenReadOnly(root, workspace, sid)
		if err != nil {
			return "", err
		}
		defer s.Close()
		return s.Show(ref)
	})
}

func statsCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("stats", flag.ContinueOnError)
	sessID := f.String("session", "", "session ID")
	agent := f.String("agent", "", "claude, codex, agy, or opencode")
	dir := f.String("dir", ".", "workspace directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return errors.New("--dir requires a value")
	}
	agents := slices.Clone(policy.Agents)
	if *agent != "" {
		if !policy.ValidAgent(*agent) {
			return fmt.Errorf("unknown agent %q", *agent)
		}
		agents = []string{*agent}
	}
	st, matched, err := app.Statistics(agents, *sessID, func(a, sid string) (session.Stats, error) {
		root, err := hookenv.StateRootForAgent(a)
		if err != nil {
			return session.Stats{}, err
		}
		s, err := session.OpenReadOnly(root, *dir, sid)
		if err != nil {
			return session.Stats{}, err
		}
		defer s.Close()
		return s.Stats(), nil
	}, func(a string) ([]session.Stats, error) {
		root, err := hookenv.StateRootForAgent(a)
		if err != nil {
			return nil, err
		}
		list, err := session.ListSessions(root, *dir)
		if err != nil {
			return nil, err
		}
		items := make([]session.Stats, 0, len(list))
		for _, item := range list {
			items = append(items, item.Stats)
		}
		return items, nil
	})
	if err != nil {
		return err
	}
	var stats any = st
	if st.AIAttempted > 0 {
		stats = struct {
			session.Stats
			Attempted          int64 `json:"ai_attempted"`
			Accepted           int64 `json:"ai_accepted"`
			RejectedInvariants int64 `json:"ai_rejected_invariants"`
			RejectedSavings    int64 `json:"ai_rejected_savings"`
			FailedOrTimeout    int64 `json:"ai_failed_or_timeout"`
		}{st, st.AIAttempted, st.AIAccepted, st.AIRejectedInvariants, st.AIRejectedSavings, st.AIFailedOrTimeout}
	}
	if *sessID != "" {
		return json.NewEncoder(out).Encode(stats)
	}
	return json.NewEncoder(out).Encode(map[string]any{"sessions": matched, "stats": stats})
}

func sessionsCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("sessions", flag.ContinueOnError)
	agent := f.String("agent", "", "claude, codex, agy, or opencode")
	dir := f.String("dir", ".", "workspace directory")
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return errors.New("--dir requires a value")
	}
	agents := slices.Clone(policy.Agents)
	if *agent != "" {
		if !policy.ValidAgent(*agent) {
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
		root, err := hookenv.StateRootForAgent(a)
		if err != nil {
			continue
		}
		list, err := session.ListSessions(root, *dir)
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
