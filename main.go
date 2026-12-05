package main

import (
	"context"
	"os"
	"os/signal"

	_ "github.com/dezhishen/tvbox-cli/adapters/v5x"
	"github.com/dezhishen/tvbox-cli/cli"
	tvbox "github.com/dezhishen/tvbox-cli/tvbox"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// v5x and cli register themselves via init(); main only assembles and runs.
	os.Exit(cli.Run(ctx, os.Args[1:], tvbox.DefaultRegistry(), os.Stdout, os.Stderr))
}
