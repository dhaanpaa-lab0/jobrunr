package web

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"strings"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/filesystem"
	"nexussds.com/jobrunr/app/backend"
)

//go:embed static
var staticFiles embed.FS

// Register mounts the HTML UI and its static assets. The job queue must
// already be open (backend.SetupRoutes).
func Register(app *fiber.App) {
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err) // embedded directory always exists
	}
	app.Use("/static", filesystem.New(filesystem.Config{
		Root:   http.FS(static),
		MaxAge: 3600,
	}))

	app.Get("/", historyPage)
	app.Get("/history/rows", historyRows)

	app.Get("/run", runPage)
	app.Get("/run/params", runParams)
	app.Post("/run/queue", runQueue)
	app.Post("/run/immediate", runImmediate)
	app.Get("/run/stream/:token", runStream)

	app.Get("/jobs", jobLookup)
	app.Get("/jobs/:id", jobPage)
	app.Get("/jobs/:id/stream", jobStream)

	app.Get("/settings", settingsPage)
	app.Post("/settings", settingsCreate)
	app.Get("/settings/:key", settingRow)
	app.Get("/settings/:key/edit", settingEditRow)
	app.Put("/settings/:key", settingUpdate)
	app.Delete("/settings/:key", settingDelete)

	app.Post("/editors", editorCreate)
	app.Get("/editors/:id/edit", editorEditPage)
	app.Get("/editors/:id", editorRowView)
	app.Put("/editors/:id", editorUpdate)
	app.Delete("/editors/:id", editorDelete)
	app.Put("/editor-settings", editorSettingsUpdate)

	app.Get("/hooks", hooksPage)
	app.Put("/hooks", hooksSave)

	app.Get("/connections", connectionsPage)
	app.Post("/connections", connectionSave)
	app.Post("/connections/key/export", keyExport)
	app.Post("/connections/key/rekey", keyRekey)
	app.Delete("/connections/:name", connectionDelete)

	app.Get("/csv/:file", csvDownload)
	app.Get("/files", filesPage)
	app.Get("/files/:name/download", fileDownload)
	app.Delete("/files/:name", fileDelete)
	app.Get("/tools", toolsPage)
	app.Get("/tools/new", toolNewPage)
	app.Post("/tools", toolCreate)
	app.Post("/tools/edit-external", backend.LaunchEditorHandler)
	app.Get("/tools/:name/edit", toolEditPage)
	app.Put("/tools/:name", toolUpdate)
	app.Delete("/tools/:name", toolDelete)
}

// render writes a templ component as the HTML response.
func render(c *fiber.Ctx, component templ.Component) error {
	var buf bytes.Buffer // render fully first so a template error can still become a 500
	if err := component.Render(c.UserContext(), &buf); err != nil {
		return err
	}
	c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
	return c.Send(buf.Bytes())
}

func renderString(c *fiber.Ctx, component templ.Component) string {
	var buf bytes.Buffer
	_ = component.Render(c.UserContext(), &buf)
	return buf.String()
}

func isHTMX(c *fiber.Ctx) bool { return c.Get("HX-Request") == "true" }

// flashError answers with an error status. htmx requests get an alert that is
// retargeted into the page's #flash area (app.js allows 4xx swaps for these).
func flashError(c *fiber.Ctx, status int, msg string) error {
	msg = strings.ReplaceAll(msg, "\n", ": ")
	if isHTMX(c) {
		c.Set("HX-Retarget", "#flash")
		c.Set("HX-Reswap", "innerHTML")
		return render(c.Status(status), Alert("danger", msg))
	}
	return c.Status(status).SendString(msg)
}
