// Command vber is the official command-line client of the vber.ai API.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"go.vber.ai/cli/internal/cmd"
	"go.vber.ai/cli/internal/ui"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	app := &cmd.App{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Getenv: os.Getenv,
		Term:   ui.DetectTerminal(os.Stdin, os.Stdout, os.Stderr, os.Getenv),
	}
	code := cmd.Execute(ctx, app, os.Args[1:])
	stop()
	os.Exit(code)
}
