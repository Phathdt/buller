package cli

import (
	"context"

	cmdrunner "github.com/phathdt/buller/cmd/runner"
	"github.com/urfave/cli/v3"
)

var RunnerCommand = &cli.Command{
	Name:  "runner",
	Usage: "Start a job runner",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		return cmdrunner.Run(ctx)
	},
}
