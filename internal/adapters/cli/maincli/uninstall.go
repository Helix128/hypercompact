package maincli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"hypercompact/internal/adapters/cli/hookscli"
	"hypercompact/internal/adapters/runner"
)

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
