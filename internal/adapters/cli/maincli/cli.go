package maincli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"hypercompact/internal/adapters/cli/hookscli"
	"hypercompact/internal/adapters/cli/proxycli"
	"hypercompact/internal/adapters/installer"
	"hypercompact/internal/adapters/runner"
	"hypercompact/internal/domain/policy"
)

// Version is set at build time via -ldflags "-X hypercompact/internal/adapters/cli/maincli.Version=...".
var Version = "dev"

const help = `Usage: hypercomp <command> [options] [--] [arguments]

  install    Interactive TUI to install hooks, MCP, and skill (or pass claude|codex|agy|opencode|all).
  uninstall  Remove hooks, MCP, and skill from a client (claude|codex|agy|opencode).
             With no target or 'all' it asks for confirmation (-y/--yes to skip) and
             also deletes the hypercomp binary.
  status     Show hook installation status and paths.
  doctor     Inspect installed clients, hooks, and state directory.
  show       Recover exact original output for a compacted reference ID.
  search     Search inside a compacted artifact by reference ID.
  around     Show matching lines with surrounding context from an artifact.
  facts      Summarize key facts from a compacted artifact.
  stats      Show compaction byte/event statistics for the workspace.
  sessions   List recorded compaction sessions for the workspace.
  skills     Modular skill-tree index, search, lazy loader, vault, and MCP stdio server.
             Commands: sync, list, search, tree, open, mcp, vault, unvault
  update     Update hypercomp from GitHub Releases.
             Select a channel with: hypercomp update channel stable|nightly
             Options: --version TAG  --dir PATH  --dry-run
  version    Show the currently installed Hypercompact version (-v, --version).
  claude     Launch Claude Code directly, or inject ephemeral hypercomp settings.
             Options: --model MODEL  --mode observe|compact
             Utilities: hypercomp claude install|uninstall|status|show|search|around|facts|stats|sessions|doctor
  codex      Launch Codex CLI natively or through the opt-in API relay.
             Options: --profile native|api  --mode observe|compact  --model MODEL
                      --session ID  --upstream URL  --api-key-env VAR  --router
             Utilities: hypercomp codex show|search|around|facts|stats|report|doctor|install|uninstall|status|sessions
  agy        Launch unmodified Antigravity CLI (agy) or manage its official plugin hooks.
             Utilities: hypercomp agy install|uninstall|status|show|search|around|facts|stats|sessions|doctor
  opencode   Launch OpenCode, or manage its Hypercompact plugin.
             Utilities: hypercomp opencode install|uninstall|status|show|search|around|facts|stats|sessions|doctor
  proxy      Direct access to the Codex local compaction relay subcommands.

Internal/compatibility plumbing: handle, exec, hooks

Examples:
  hypercomp install
  hypercomp status
  hypercomp claude
  hypercomp codex --profile api --mode compact -- exec "Run tests"
`

var (
	execCommand = exec.CommandContext
	lookPath    = exec.LookPath
	executable  = os.Executable
)

// Run dispatches all hypercomp CLI commands.
func Run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 {
		_, err := io.WriteString(out, help)
		return err
	}
	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "-h", "--help", "help":
		_, err := io.WriteString(out, help)
		return err
	case "version", "-v", "--version":
		if hasFlagArg(rest, "-h", "--help") {
			_, err := io.WriteString(out, help)
			return err
		}
		return versionCmd(out)
	case "install":
		return installCmd(ctx, rest, in, out, errOut)
	case "uninstall":
		return uninstallCmd(ctx, rest, in, out, errOut)
	case "status", "doctor", "show", "search", "around", "facts", "stats", "sessions", "skills", "update", "handle", "exec":
		return hookscli.Run(ctx, args, in, out, errOut)
	case "hooks":
		return hookscli.Run(ctx, rest, in, out, errOut)
	case "proxy":
		return proxycli.Run(ctx, rest, in, out)
	case "claude":
		return claudeCmd(ctx, rest, in, out, errOut)
	case "codex":
		return codexCmd(ctx, rest, in, out, errOut)
	case "agy":
		return agyCmd(ctx, rest, in, out, errOut)
	case "opencode":
		return opencodeCmd(ctx, rest, in, out, errOut)
	default:
		fmt.Fprintf(errOut, "hypercomp: unknown command %q; see hypercomp --help\n", cmd)
		return &runner.ExitError{Code: 2}
	}
}

func versionCmd(out io.Writer) error {
	resolved := Version
	if resolved == "" || resolved == "dev" {
		if selfBin, err := executable(); err == nil && selfBin != "" {
			if gitBin, err := lookPath("git"); err == nil && gitBin != "" {
				b, err := exec.Command(gitBin, "-C", filepath.Dir(selfBin), "describe", "--tags", "--always", "--dirty").Output()
				if err == nil {
					if v := strings.TrimSpace(string(b)); v != "" {
						resolved = v
					}
				}
			}
		}
		if resolved == "" {
			resolved = "dev"
		}
	}
	_, err := fmt.Fprintf(out, "hypercomp %s\n", resolved)
	return err
}

func isTTY(v any) bool {
	f, ok := v.(*os.File)
	if !ok || f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func hasTargetArg(args []string) bool {
	for _, a := range args {
		switch a {
		case "claude", "codex", "agy", "opencode", "all":
			return true
		}
	}
	return false
}

func hasFlagArg(args []string, names ...string) bool {
	for _, a := range args {
		for _, n := range names {
			if a == n {
				return true
			}
		}
	}
	return false
}

func installCmd(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if hasTargetArg(args) || hasFlagArg(args, "--tui", "-h", "--help", "help") {
		return hookscli.Run(ctx, append([]string{"install"}, args...), in, out, errOut)
	}
	if isTTY(in) && isTTY(out) {
		return hookscli.Run(ctx, append([]string{"install", "--tui"}, args...), in, out, errOut)
	}
	return hookscli.Run(ctx, append([]string{"install", "all"}, args...), in, out, errOut)
}

func uninstallCmd(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if hasFlagArg(args, "-h", "--help", "help") {
		return hookscli.Run(ctx, append([]string{"uninstall"}, args...), in, out, errOut)
	}

	full := true
	assumeYes := false
	var filtered []string
	for _, a := range args {
		switch a {
		case "claude", "codex", "agy", "opencode":
			full = false
			filtered = append(filtered, a)
		case "all":
			filtered = append(filtered, a)
		case "-y", "--yes":
			assumeYes = true
		default:
			filtered = append(filtered, a)
		}
	}

	if !full {
		return hookscli.Run(ctx, append([]string{"uninstall"}, filtered...), in, out, errOut)
	}
	// Flags alone (e.g. --scope project) never select the delete-binary path;
	// it needs an explicit "all" or -y/--yes (or no arguments at all).
	if len(filtered) > 0 && !assumeYes && !hasTargetArg(filtered) {
		return hookscli.Run(ctx, append([]string{"uninstall"}, filtered...), in, out, errOut)
	}

	selfBin, err := executable()
	if err != nil {
		return err
	}
	binDir := filepath.Dir(selfBin)

	if !assumeYes {
		fmt.Fprintln(out, "This removes hooks, MCP, and skills for Claude Code, Codex CLI, and Antigravity,")
		fmt.Fprintf(out, "and deletes hypercomp from %s.\n", binDir)
		fmt.Fprint(out, "Continue? [y/N] ")
		reader := bufio.NewReader(in)
		line, _ := reader.ReadString('\n')
		ans := strings.TrimSpace(line)
		switch ans {
		case "y", "Y", "yes", "YES":
		default:
			fmt.Fprintln(out, "Cancelled.")
			return &runner.ExitError{Code: 1}
		}
	}

	var hooksArgs []string
	hooksArgs = append(hooksArgs, "uninstall", "all")
	for _, a := range filtered {
		if a == "all" {
			continue
		}
		hooksArgs = append(hooksArgs, a)
	}
	if err := hookscli.Run(ctx, hooksArgs, in, out, errOut); err != nil {
		return err
	}

	if err := removeBinaries(selfBin); err != nil {
		return err
	}
	fmt.Fprintf(out, "Removed hypercomp from %s\n", binDir)
	return nil
}

func claudeCmd(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "install", "uninstall":
			return hookscli.Run(ctx, append([]string{args[0], "claude"}, args[1:]...), in, out, errOut)
		case "status", "doctor":
			return hookscli.Run(ctx, args, in, out, errOut)
		case "show", "search", "around", "facts", "stats", "sessions":
			return hookscli.Run(ctx, append([]string{args[0], "--agent", "claude"}, args[1:]...), in, out, errOut)
		}
	}

	var model, mode string
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--model" || arg == "--mode":
			if i+1 >= len(args) {
				fmt.Fprintf(errOut, "hypercomp: %s requires a value\n", arg)
				return &runner.ExitError{Code: 2}
			}
			if arg == "--model" {
				model = args[i+1]
			} else {
				mode = args[i+1]
			}
			i++
		case strings.HasPrefix(arg, "--model="):
			model = strings.TrimPrefix(arg, "--model=")
		case strings.HasPrefix(arg, "--mode="):
			mode = strings.TrimPrefix(arg, "--mode=")
		case arg == "--":
			rest = append(rest, args[i+1:]...)
			i = len(args)
		default:
			rest = append(rest, args[i:]...)
			i = len(args)
		}
	}

	claudeBin, err := lookPath("claude")
	if err != nil {
		fmt.Fprintln(errOut, "hypercomp: install Claude Code and add claude to PATH.")
		return &runner.ExitError{Code: 127, Err: err}
	}

	var launchArgs []string
	var extraDir string
	if mode != "" {
		if !policy.ValidMode(mode) {
			fmt.Fprintln(errOut, "hypercomp: --mode must be observe or compact")
			return &runner.ExitError{Code: 2}
		}
		selfBin, err := executable()
		if err != nil {
			return err
		}
		extraDir = filepath.Dir(selfBin)
		hookEntry := installer.HookEntry(selfBin, "claude", mode)
		settingsDoc := map[string]any{
			"hooks": map[string]any{
				"SessionStart": []any{
					map[string]any{"matcher": "compact", "hooks": []any{hookEntry}},
				},
				"PreToolUse": []any{
					map[string]any{"matcher": "Bash", "hooks": []any{hookEntry}},
				},
				"PostToolUse": []any{
					map[string]any{"matcher": "Bash|Grep|Glob|WebFetch|WebSearch|mcp__.*", "hooks": []any{hookEntry}},
				},
				"PostToolUseFailure": []any{
					map[string]any{"matcher": "Bash", "hooks": []any{hookEntry}},
				},
				"PreCompact": []any{
					map[string]any{"hooks": []any{hookEntry}},
				},
				"PostCompact": []any{
					map[string]any{"hooks": []any{hookEntry}},
				},
			},
		}
		settingsBytes, err := json.Marshal(settingsDoc)
		if err != nil {
			return err
		}
		if model != "" {
			launchArgs = append(launchArgs, "--model", model)
		}
		launchArgs = append(launchArgs, "--settings", string(settingsBytes))
	} else if model != "" {
		launchArgs = append(launchArgs, "--model", model)
	}
	launchArgs = append(launchArgs, rest...)

	return runClient(ctx, claudeBin, launchArgs, extraDir, in, out, errOut)
}

func codexCmd(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "show", "search", "around", "facts", "stats", "report", "doctor":
			return proxycli.Run(ctx, args, in, out)
		case "install", "uninstall":
			return hookscli.Run(ctx, append([]string{args[0], "codex"}, args[1:]...), in, out, errOut)
		case "status":
			return hookscli.Run(ctx, args, in, out, errOut)
		case "sessions":
			return hookscli.Run(ctx, append([]string{"sessions", "--agent", "codex"}, args[1:]...), in, out, errOut)
		}
	}

	profile := "native"
	var mode, model, session, upstream, apiKeyEnv string
	var router bool
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--profile" || arg == "--mode" || arg == "--model" || arg == "--session" || arg == "--upstream" || arg == "--api-key-env":
			if i+1 >= len(args) {
				fmt.Fprintf(errOut, "hypercomp: %s requires a value\n", arg)
				return &runner.ExitError{Code: 2}
			}
			val := args[i+1]
			switch arg {
			case "--profile":
				profile = val
			case "--mode":
				mode = val
			case "--model":
				model = val
			case "--session":
				session = val
			case "--upstream":
				upstream = val
			case "--api-key-env":
				apiKeyEnv = val
			}
			i++
		case strings.HasPrefix(arg, "--profile="):
			profile = strings.TrimPrefix(arg, "--profile=")
		case strings.HasPrefix(arg, "--mode="):
			mode = strings.TrimPrefix(arg, "--mode=")
		case strings.HasPrefix(arg, "--model="):
			model = strings.TrimPrefix(arg, "--model=")
		case strings.HasPrefix(arg, "--session="):
			session = strings.TrimPrefix(arg, "--session=")
		case strings.HasPrefix(arg, "--upstream="):
			upstream = strings.TrimPrefix(arg, "--upstream=")
		case strings.HasPrefix(arg, "--api-key-env="):
			apiKeyEnv = strings.TrimPrefix(arg, "--api-key-env=")
		case arg == "--router":
			router = true
		case arg == "--":
			rest = append(rest, args[i+1:]...)
			i = len(args)
		default:
			rest = append(rest, args[i:]...)
			i = len(args)
		}
	}

	if _, err := lookPath("codex"); err != nil {
		fmt.Fprintln(errOut, "hypercomp: install Codex CLI and add codex to PATH.")
		return &runner.ExitError{Code: 127, Err: err}
	}

	proxyArgs := []string{"run", "codex", "--profile", profile}
	if mode != "" {
		proxyArgs = append(proxyArgs, "--mode", mode)
	}
	if model != "" {
		proxyArgs = append(proxyArgs, "--model", model)
	}
	if session != "" {
		proxyArgs = append(proxyArgs, "--session", session)
	}
	if upstream != "" {
		proxyArgs = append(proxyArgs, "--upstream", upstream)
	}
	if apiKeyEnv != "" {
		proxyArgs = append(proxyArgs, "--api-key-env", apiKeyEnv)
	}
	if router {
		proxyArgs = append(proxyArgs, "--router")
	}
	proxyArgs = append(proxyArgs, "--")
	proxyArgs = append(proxyArgs, rest...)
	return proxycli.Run(ctx, proxyArgs, in, out)
}

func agyCmd(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "install", "uninstall":
			return hookscli.Run(ctx, append([]string{args[0], "agy"}, args[1:]...), in, out, errOut)
		case "status", "doctor":
			return hookscli.Run(ctx, args, in, out, errOut)
		case "show", "search", "around", "facts", "stats", "sessions":
			return hookscli.Run(ctx, append([]string{args[0], "--agent", "agy"}, args[1:]...), in, out, errOut)
		}
	}

	agyBin, err := lookPath("agy")
	if err != nil {
		fmt.Fprintln(errOut, "hypercomp: install Antigravity CLI and add agy to PATH.")
		return &runner.ExitError{Code: 127, Err: err}
	}
	return runClient(ctx, agyBin, args, "", in, out, errOut)
}

func opencodeCmd(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "install", "uninstall":
			return hookscli.Run(ctx, append([]string{args[0], "opencode"}, args[1:]...), in, out, errOut)
		case "status", "doctor":
			return hookscli.Run(ctx, args, in, out, errOut)
		case "show", "search", "around", "facts", "stats", "sessions":
			return hookscli.Run(ctx, append([]string{args[0], "--agent", "opencode"}, args[1:]...), in, out, errOut)
		}
	}

	opencodeBin, err := lookPath("opencode")
	if err != nil {
		fmt.Fprintln(errOut, "hypercomp: install OpenCode and add opencode to PATH.")
		return &runner.ExitError{Code: 127, Err: err}
	}
	return runClient(ctx, opencodeBin, args, "", in, out, errOut)
}

func runClient(ctx context.Context, bin string, args []string, prependPath string, in io.Reader, out, errOut io.Writer) error {
	cmd := execCommand(ctx, bin, args...)
	cmd.Stdin = in
	cmd.Stdout = out
	cmd.Stderr = errOut
	if prependPath != "" {
		cmd.Env = prependPathEnv(os.Environ(), prependPath)
	}
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return &runner.ExitError{Code: exitErr.ExitCode(), Err: err}
		}
		return err
	}
	return nil
}

func prependPathEnv(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	found := false
	for _, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			cur := strings.TrimPrefix(entry, "PATH=")
			if cur != "" {
				out = append(out, "PATH="+dir+string(os.PathListSeparator)+cur)
			} else {
				out = append(out, "PATH="+dir)
			}
			found = true
			continue
		}
		out = append(out, entry)
	}
	if !found {
		out = append(out, "PATH="+dir)
	}
	return out
}
