package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"hypercompact/internal/adapters/cli/proxycli"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := proxycli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout); err != nil {
		var exitErr *proxycli.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		fmt.Fprintln(os.Stderr, "hc-proxy:", err)
		os.Exit(1)
	}
}
