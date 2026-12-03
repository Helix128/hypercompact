package hookscli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"hypercompact/internal/adapters/release"
	"hypercompact/internal/adapters/runner"
	"hypercompact/internal/application/update"
)

const updateUsage = "Usage: hypercomp update [--version TAG | channel stable|nightly] [--dir PATH] [--dry-run] [--help]"

func updateCmd(ctx context.Context, args []string, out, errOut io.Writer) error {
	if len(args) > 0 && args[0] == "help" {
		_, err := fmt.Fprintln(out, updateUsage)
		return err
	}
	invalid := func() error {
		fmt.Fprintln(errOut, updateUsage)
		return &runner.ExitError{Code: 2}
	}
	channel := ""
	if len(args) > 0 && args[0] == "channel" {
		if len(args) < 2 || (args[1] != "stable" && args[1] != "nightly") {
			return invalid()
		}
		channel, args = args[1], args[2:]
	}

	flags := flag.NewFlagSet("update", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() {}
	version := flags.String("version", updateEnv("HYPERCOMPACT_VERSION", "latest"), "")
	dir := flags.String("dir", os.Getenv("HYPERCOMPACT_INSTALL_DIR"), "")
	dryRun := flags.Bool("dry-run", false, "")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(out, updateUsage)
		return err
	}
	if err != nil || flags.NArg() > 0 {
		return invalid()
	}
	conflict := false
	flags.Visit(func(f *flag.Flag) { conflict = conflict || f.Name == "version" && channel != "" })
	if conflict {
		return invalid()
	}
	if *dir == "" {
		executable, err := os.Executable()
		if err != nil {
			return err
		}
		*dir = filepath.Dir(executable)
	}
	source := release.NewGitHub(updateEnv("HYPERCOMPACT_RELEASES_API_URL", "https://api.github.com/repos/Helix128/hypercompact/releases"))
	baseURL := updateEnv("HYPERCOMPACT_BASE_URL", "https://github.com/Helix128/hypercompact/releases")
	plan, err := update.Resolve(ctx, source, channel, *version, baseURL, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	if *dryRun {
		_, err = fmt.Fprintf(out, "OS: %s\nArch: %s\nVersion: %s\nArchive URL: %s\nChecksums URL: %s\nInstall dir: %s\n", runtime.GOOS, runtime.GOARCH, plan.Version, plan.ArchiveURL, plan.ChecksumsURL, *dir)
		return err
	}
	if err := update.Apply(ctx, source, plan, func(bundle update.Bundle) error {
		return release.Install(*dir, bundle)
	}); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Updated hypercomp, hc-hooks, and hc-proxy in %s (%s)\n", *dir, plan.Version)
	return err
}

func updateEnv(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
