package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/openkubes/ok-fleet/fleetcli"
)

var productName = "OK Fleet"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := fleetcli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, productName); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
