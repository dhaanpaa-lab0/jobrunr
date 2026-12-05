package cmd

import (
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/spf13/cobra"

	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/config"
	"nexussds.com/jobrunr/app/web"
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start the web UI and API server (default command)",
	RunE:  func(cmd *cobra.Command, _ []string) error { return serve() },
}

func init() { rootCmd.AddCommand(serveCmd) }

func serve() error {
	fiberApp := fiber.New(fiber.Config{AppName: config.Brand()})
	fiberApp.Use(logger.New())

	// JSON API (opens the job queue), then the HTML UI on top of it.
	backend.SetupRoutes(fiberApp)
	web.Register(fiberApp)

	return fiberApp.Listen(":" + config.Port())
}
