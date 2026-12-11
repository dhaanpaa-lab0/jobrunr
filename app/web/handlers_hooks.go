package web

import (
	"net/url"

	"github.com/gofiber/fiber/v2"
	"nexussds.com/jobrunr/app/backend/toolmanager"
)

// hooksPage edits the global before/after scripts (global_hooks.yaml).
func hooksPage(c *fiber.Ctx) error {
	g, err := toolmanager.ReadGlobalHooks()
	problem := ""
	if err != nil {
		// Show the problem and an empty editor: saving replaces the broken file.
		problem = err.Error()
		g = toolmanager.GlobalHooks{}
	}
	for _, e := range []*toolmanager.EventScript{&g.Before, &g.After, &g.BeforeFile, &g.AfterFile} {
		if e.File != "" {
			e.Script = "" // the text lives in the file
		}
	}
	return render(c, HooksPage(g, c.Query("notice"), problem, editorUI(c)))
}

func hooksSave(c *fiber.Ctx) error {
	g := toolmanager.GlobalHooks{Before: eventFromForm(c, "before"), After: eventFromForm(c, "after"), BeforeFile: eventFromForm(c, "onfile"), AfterFile: eventFromForm(c, "afterfile")}
	if err := toolmanager.WriteGlobalHooks(g); err != nil {
		return toolFileError(c, err)
	}
	target := "/hooks?notice=" + url.QueryEscape("Saved the global hooks")
	if isHTMX(c) {
		c.Set("HX-Redirect", target)
		return c.Status(fiber.StatusOK).Send(nil)
	}
	return c.Redirect(target, fiber.StatusSeeOther)
}
