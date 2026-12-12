package cli

import (
	"context"

	cmdopenapi "github.com/phathdt/buller/cmd/openapi"
	"github.com/urfave/cli/v3"
)

var OpenapiCommand = &cli.Command{
	Name:    "openapi-export",
	Aliases: []string{"openapi"},
	Usage:   "Export OpenAPI spec to a file",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:    "output",
			Aliases: []string{"o"},
			Value:   "openapi.yaml",
			Usage:   "Output file path",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		return cmdopenapi.Export(ctx, cmd.String("output"))
	},
}
