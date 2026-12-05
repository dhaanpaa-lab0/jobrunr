package main

import (
	"embed"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/websocket/v2"
	"io/fs"
	"log"
	"strings"

	"nexussds.com/jobrunr/app/backend"
)

//go:embed web/dist
var app embed.FS

func main() {
	// Create a new Fiber app
	fiberApp := fiber.New(fiber.Config{
		AppName: "Job Runner",
	})

	// Add middleware
	fiberApp.Use(logger.New())

	// WebSocket middleware
	fiberApp.Use("/ws", func(c *fiber.Ctx) error {
		// IsWebSocketUpgrade returns true if the client
		// requested upgrade to the WebSocket protocol
		if websocket.IsWebSocketUpgrade(c) {
			c.Locals("allowed", true)
			return c.Next()
		}
		return fiber.ErrUpgradeRequired
	})

	dist, err := fs.Sub(app, "web/dist")
	if err != nil {
		log.Fatalf("dist file server")
		return
	}

	// Add this temporarily to debug
	files, _ := app.ReadDir("web/dist")
	for _, f := range files {
		log.Printf("Found file: %s", f.Name())
	}

	// Setup API routes from backend package
	backend.SetupRoutes(fiberApp)

	// Static file handling for root path
	fiberApp.Get("/", func(c *fiber.Ctx) error {
		content, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("Error reading index.html")
		}
		c.Set("Content-Type", "text/html")
		return c.Send(content)
	})

	// Serve other static files
	fiberApp.Get("/*", func(c *fiber.Ctx) error {
		filepath := c.Params("*")

		// Try to serve the file directly
		content, err := fs.ReadFile(dist, filepath)
		if err == nil {
			contentTypes := map[string]string{
				".js":    "application/javascript",
				".css":   "text/css",
				".woff2": "font/woff2",
				".woff":  "font/woff",
				".ttf":   "font/ttf",
			}

			if contentType, exists := contentTypes[filepath[strings.LastIndex(filepath, "."):]]; exists {
				c.Set("Content-Type", contentType)
			} else {
				// Set content type based on file extension
				c.Type(filepath)
			}
			return c.Send(content)
		}

		// If file not found, serve index.html for SPA routing
		content, err = fs.ReadFile(dist, "index.html")
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("Error reading index.html")
		}
		c.Set("Content-Type", "text/html")
		return c.Send(content)
	})

	// Start the server
	log.Fatal(fiberApp.Listen(":8089"))
}
