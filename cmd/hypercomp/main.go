package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"hypercompact/internal/adapters/cli/maincli"
	"hypercompact/internal/adapters/cli/proxycli"
	"hypercompact/internal/adapters/runner"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := maincli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		var runExit *runner.ExitError
		if errors.As(err, &runExit) {
			os.Exit(runExit.Code)
		}
		var proxyExit *proxycli.ExitError
		if errors.As(err, &proxyExit) {
			os.Exit(proxyExit.Code)
		}
		fmt.Fprintln(os.Stderr, "hypercomp:", err)
		os.Exit(1)
	}
}
