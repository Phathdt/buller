package main

import (
	"context"
	"fmt"
	"os"

	bullercli "github.com/phathdt/buller/cli"
	"github.com/urfave/cli/v3"
)

func main() {
	app := &cli.Command{
		Name:    "buller",
		Usage:   "Buller CI/CD platform",
		Version: "0.1.0",
		Commands: []*cli.Command{
			bullercli.ControlCommand,
			bullercli.RunnerCommand,
			bullercli.EdgeCommand,
			bullercli.OpenapiCommand,
		},
	}

	if err := app.Run(context.Background(), os.Args); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
