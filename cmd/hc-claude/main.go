package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"hypercompact/internal/claudecli"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := claudecli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "hc-claude:", err)
		os.Exit(1)
	}
}
