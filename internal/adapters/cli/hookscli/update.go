package hookscli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"

	"hypercompact/internal/adapters/release"
	"hypercompact/internal/adapters/runner"
	"hypercompact/internal/application/update"
)

const updateUsage = "usage: hypercomp update [--version TAG | channel stable|nightly] [--dir PATH] [--dry-run] [--help]"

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
	name := release.ExecutableName()
	if *dir == "" {
		var err error
		if *dir, name, err = selfTarget(os.Executable); err != nil {
			return err
		}
	}
	apiURL := updateEnv("HYPERCOMPACT_RELEASES_API_URL", "https://api.github.com/repos/Helix128/hypercompact/releases")
	baseURL := updateEnv("HYPERCOMPACT_BASE_URL", "https://github.com/Helix128/hypercompact/releases")
	for name, u := range map[string]string{"HYPERCOMPACT_RELEASES_API_URL": apiURL, "HYPERCOMPACT_BASE_URL": baseURL} {
		if err := checkSecureURL(name, u); err != nil {
			return err
		}
	}
	keysOverride := os.Getenv("HYPERCOMPACT_TRUSTED_PUBKEYS")
	// Test-only override: honoured solely when both URLs are loopback http, so env alone cannot downgrade production. Checked before any network access.
	if keysOverride != "" && (!isLoopbackHTTP(apiURL) || !isLoopbackHTTP(baseURL)) {
		return errors.New("HYPERCOMPACT_TRUSTED_PUBKEYS is only allowed with loopback http release URLs")
	}
	source := release.NewGitHub(apiURL)
	plan, err := update.Resolve(ctx, source, channel, *version, baseURL, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	if keysOverride != "" {
		if plan.Keys, err = update.ParseKeys(keysOverride); err != nil {
			return err
		}
	}
	if *dryRun {
		_, err = fmt.Fprintf(out, "OS: %s\nArch: %s\nVersion: %s\nArchive URL: %s\nChecksums URL: %s\nInstall dir: %s\n", runtime.GOOS, runtime.GOARCH, plan.Version, plan.ArchiveURL, plan.ChecksumsURL, *dir)
		return err
	}
	if err := update.Apply(ctx, source, plan, func(bundle update.Bundle) error {
		return release.InstallAs(*dir, name, bundle)
	}); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Updated hypercomp in %s (%s)\n", *dir, plan.Version)
	return err
}

func updateEnv(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

// checkSecureURL requires https; plain http is allowed only for loopback hosts.
func checkSecureURL(name, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%s: invalid URL %q", name, raw)
	}
	if u.Scheme == "https" || isLoopbackHTTP(raw) {
		return nil
	}
	return fmt.Errorf("%s must use https (http only allowed for loopback): %q", name, raw)
}

func isLoopbackHTTP(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}
	h := u.Hostname()
	ip := net.ParseIP(h)
	return h == "localhost" || (ip != nil && ip.IsLoopback())
}

// selfTarget returns the directory and file name of the real running binary,
// following symlinks so a renamed or linked binary updates itself.
func selfTarget(executable func() (string, error)) (dir, name string, err error) {
	path, err := executable()
	if err != nil {
		return "", "", err
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return "", "", err
	}
	return filepath.Dir(path), filepath.Base(path), nil
}
