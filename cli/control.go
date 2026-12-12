package cli

import (
	"context"

	cmdcontrol "github.com/phathdt/buller/cmd/control"
	"github.com/urfave/cli/v3"
)

var ControlCommand = &cli.Command{
	Name:  "control",
	Usage: "Start the control plane (API server + scheduler)",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		return cmdcontrol.Run(ctx)
	},
}
