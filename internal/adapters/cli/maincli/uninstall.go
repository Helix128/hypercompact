package maincli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"hypercompact/internal/adapters/cli/hookscli"
	"hypercompact/internal/adapters/cli/proxycli"
	"hypercompact/internal/adapters/hookenv"
	"hypercompact/internal/adapters/installer"
	"hypercompact/internal/adapters/runner"
	session "hypercompact/internal/adapters/storage/fs"
	"hypercompact/internal/domain/policy"
)

func uninstallCmd(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if hasFlagArg(args, "-h", "--help", "help") {
		return hookscli.Run(ctx, append([]string{"uninstall"}, args...), in, out, errOut)
	}

	var targets, flags []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			targets = append(targets, a)
			continue
		}
		flags = append(flags, a)
		if name := strings.TrimLeft(a, "-"); (name == "scope" || name == "dir") && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	f := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	f.SetOutput(errOut)
	var yes bool
	f.BoolVar(&yes, "yes", false, "do not ask")
	f.BoolVar(&yes, "y", false, "do not ask")
	purge := f.Bool("purge", false, "also delete stored outputs and statistics")
	scope := f.String("scope", "user", "user or project")
	dir := f.String("dir", ".", "project directory when --scope project")
	if err := f.Parse(flags); err != nil {
		return err
	}
	if *scope != "user" && *scope != "project" {
		return errors.New("--scope must be user or project; nothing was changed")
	}
	if len(targets) > 1 {
		return errors.New("name one client, or all; nothing was changed")
	}

	full := len(targets) == 0 || targets[0] == "all"
	if *purge && (!full || *scope != "user") {
		return errors.New("--purge only works when uninstalling everything, without a client name or --scope project; nothing was changed")
	}
	scopeArgs := []string{"--scope", *scope, "--dir", *dir}
	if !full {
		return hookscli.Run(ctx, append([]string{"uninstall", targets[0]}, scopeArgs...), in, out, errOut)
	}
	// Flags alone (e.g. --scope project) never select the delete-binary path;
	// it needs "all", --yes, --purge, or no arguments at all.
	if len(targets) == 0 && !yes && !*purge && len(flags) > 0 {
		return hookscli.Run(ctx, append([]string{"uninstall"}, flags...), in, out, errOut)
	}

	selfBin, err := executable()
	if err != nil {
		return err
	}
	binDir := filepath.Dir(selfBin)
	data, dataErr := storedData()
	if dataErr != nil && *purge {
		return fmt.Errorf("cannot find the stored data, so nothing was changed: %w", dataErr)
	}

	if !yes {
		if !interactive(in) || !interactive(out) {
			fmt.Fprintln(errOut, "Nothing was changed. There is no terminal to ask in; add --yes to uninstall without a question.")
			return &runner.ExitError{Code: 1}
		}
		fmt.Fprintln(out, "This removes hooks, MCP, and skills for Claude Code, Codex CLI, Antigravity, and OpenCode,")
		fmt.Fprintf(out, "and deletes hypercomp from %s.\n", binDir)
		switch {
		case *purge:
			fmt.Fprintf(out, "Stored outputs and statistics in %s are deleted too.\n", data)
		case data.String() != "":
			fmt.Fprintf(out, "Stored outputs and statistics in %s are kept.\n", data)
		}
		fmt.Fprint(out, "Continue? [y/N] ")
		line, _ := bufio.NewReader(in).ReadString('\n')
		switch strings.TrimSpace(line) {
		case "y", "Y", "yes", "YES":
		default:
			fmt.Fprintln(out, "Cancelled.")
			return &runner.ExitError{Code: 1}
		}
	}

	if err := hookscli.Run(ctx, append([]string{"uninstall", "all"}, scopeArgs...), in, out, errOut); err != nil {
		fmt.Fprintln(out, "hypercomp was not removed. Fix the problem above and run uninstall again.")
		return err
	}
	if err := removeBinaries(selfBin); err != nil {
		return fmt.Errorf("could not delete hypercomp from %s: %w", binDir, err)
	}
	fmt.Fprintf(out, "Removed hypercomp from %s\n", binDir)
	for _, agent := range policy.Agents {
		for _, entry := range installer.EditedEntries(agent, *scope, *dir) {
			// Others were named as kept and still work.
			if startsRemoved(entry, selfBin) {
				fmt.Fprintf(out, "%s: %s will fail until you remove it, because hypercomp is gone.\n", agent, entry.Name)
			}
		}
	}

	switch {
	case *purge:
		left, err := data.purge()
		if err != nil {
			fmt.Fprintf(out, "Some stored outputs and statistics could not be deleted:\n%v\n", err)
			return &runner.ExitError{Code: 1}
		}
		if len(left) == 0 {
			fmt.Fprintf(out, "Deleted the stored outputs and statistics in %s.\n", data)
			break
		}
		fmt.Fprintf(out, "Deleted the stored outputs and statistics in %s, except these.\n", data)
		fmt.Fprintln(out, "They were left because they may not be Hypercompact's:")
		for _, path := range left {
			fmt.Fprintf(out, "  %s\n", path)
		}
	case data.String() != "":
		fmt.Fprintf(out, "Stored outputs and statistics were kept in %s.\n", data)
	}
	return nil
}

// dataDirs are the folders that hold stored outputs and statistics.
type dataDirs struct{ hooks, codex string }

// storedData returns both folders; one that cannot be found is left empty.
func storedData() (dataDirs, error) {
	hooks, hooksErr := hookenv.StateRoot()
	codex, codexErr := proxycli.StateRoot()
	return dataDirs{hooks, codex}, errors.Join(hooksErr, codexErr)
}

func (d dataDirs) String() string {
	parent := filepath.Dir(d.hooks)
	switch {
	case d.hooks == "":
		return d.codex
	case d.codex == "" || filepath.Clean(d.codex) == filepath.Clean(d.hooks):
		return d.hooks
	case d.hooks == filepath.Join(parent, "hooks") && d.codex == filepath.Join(parent, "codex"):
		return parent
	}
	return d.hooks + " and " + d.codex
}

func (d dataDirs) purge() (left []string, err error) {
	// Only folders Hypercompact named itself are removed once empty; a folder
	// the user pointed a variable at stays.
	var own []string
	var errs []error
	for _, agent := range policy.Agents {
		root := filepath.Join(d.hooks, agent)
		kept, err := session.Purge(root)
		left, errs = append(left, kept...), append(errs, err)
		own = append(own, root)
	}
	kept, err := session.Purge(d.codex)
	left, errs = append(left, kept...), append(errs, err)
	if err := errors.Join(errs...); err != nil {
		return left, err
	}
	hooksDefault, codexDefault := os.Getenv("HC_HOOKS_STATE_DIR") == "", os.Getenv("HC_CODEX_STATE_DIR") == ""
	if hooksDefault {
		own = append(own, d.hooks)
	}
	if codexDefault {
		own = append(own, d.codex)
	}
	if hooksDefault && codexDefault {
		own = append(own, filepath.Dir(d.hooks))
	}
	for _, path := range own {
		if info, err := os.Lstat(path); err == nil && info.IsDir() {
			_ = os.Remove(path) // fails, keeping the folder, when anything is left in it
		}
	}
	return left, nil
}

// startsRemoved reports whether entry runs one of the programs removeBinaries
// deletes, named by its path or found on PATH.
func startsRemoved(entry installer.Entry, selfBin string) bool {
	for _, name := range []string{filepath.Base(selfBin), "hypercomp", "hc-hooks", "hc-proxy", "hc-claude"} {
		for _, file := range []string{name, name + ".exe"} {
			if entry.Starts(file) || entry.Starts(filepath.Join(filepath.Dir(selfBin), file)) {
				return true
			}
		}
	}
	return false
}
