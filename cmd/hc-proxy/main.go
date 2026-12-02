package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"hypercompact/internal/codexproxy"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := codexproxy.Run(ctx, os.Args[1:], os.Stdin, os.Stdout); err != nil {
		var exitErr *codexproxy.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		fmt.Fprintln(os.Stderr, "hc-proxy:", err)
		os.Exit(1)
	}
}
