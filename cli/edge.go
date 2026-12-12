package cli

import (
	"context"

	cmdedge "github.com/phathdt/buller/cmd/edge"
	"github.com/urfave/cli/v3"
)

var EdgeCommand = &cli.Command{
	Name:  "edge",
	Usage: "Start the Edge Gateway",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		return cmdedge.Run(ctx)
	},
}
