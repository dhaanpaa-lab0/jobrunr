package cmd

import (
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/spf13/cobra"

	"nexussds.com/jobrunr/app/auth"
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
	fiberApp := fiber.New(fiber.Config{AppName: config.Brand(), ErrorHandler: backend.ErrorHandler})
	fiberApp.Use(logger.New())

	// Authentication wraps every route registered after it. The service reads
	// its stored settings from the job queue, which SetupRoutes opens.
	authSvc := auth.NewService(backend.Queue)
	fiberApp.Use(authSvc.Middleware())

	// JSON API (opens the job queue), then the HTML UI on top of it.
	backend.SetupRoutes(fiberApp)
	authSvc.Config() // load (and, on first run, seed) the auth settings now so problems show at startup
	web.RegisterAuth(fiberApp, authSvc)
	web.Register(fiberApp)

	return fiberApp.Listen(":" + config.Port())
}
