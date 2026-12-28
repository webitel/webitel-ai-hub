package server

import (
	"context"
	"log/slog"

	"github.com/urfave/cli/v2"

	"github.com/webitel/webitel-ai-hub/config"
)

// CMD returns the long-running server command.
func CMD() *cli.Command {
	return &cli.Command{
		Name:    "server",
		Aliases: []string{"s"},
		Usage:   "Run the service",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "config_file",
				Usage: "Path to the configuration file",
			},
		},
		Action: run,
	}
}

func run(c *cli.Context) error {
	cfg, err := config.LoadServerConfig()
	if err != nil {
		return err
	}

	app := NewApp(cfg)
	if err := app.Start(c.Context); err != nil {
		return err
	}

	// Besides a signal, the gRPC server ends the wait when it stops serving.
	reason := <-app.Wait()

	slog.Info("shutting down", "reason", reason.String())

	ctx, cancel := context.WithTimeout(context.Background(), app.StopTimeout())
	defer cancel()

	if err := app.Stop(ctx); err != nil {
		return err
	}

	if reason.ExitCode != 0 {
		return cli.Exit("the gRPC server stopped serving", reason.ExitCode)
	}

	return nil
}
