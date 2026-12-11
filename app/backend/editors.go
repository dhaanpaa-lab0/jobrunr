package backend

import (
	"errors"
	"os/exec"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"nexussds.com/jobrunr/app/extedit"
	"nexussds.com/jobrunr/app/queue"
)

// EditorStatus is an editor plus whether its program is on the server's PATH.
type EditorStatus struct {
	queue.Editor
	Found bool `json:"found"`
}

// EditorStatuses lists the configured editors with their PATH status.
func EditorStatuses() ([]EditorStatus, error) {
	list, err := jobQueue.ListEditors()
	if err != nil {
		return nil, err
	}
	out := make([]EditorStatus, len(list))
	for i, e := range list {
		_, lookErr := exec.LookPath(e.Command)
		out[i] = EditorStatus{Editor: e, Found: lookErr == nil}
	}
	return out, nil
}

// EditorError turns a queue or launch error into an HTTP error.
func EditorError(err error) error {
	if ue, ok := errors.AsType[*extedit.UserError](err); ok {
		return fiber.NewError(fiber.StatusUnprocessableEntity, ue.Msg)
	}
	switch {
	case errors.Is(err, queue.ErrInvalidEditor):
		return fiber.NewError(fiber.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, queue.ErrNotFound):
		return fiber.NewError(fiber.StatusNotFound, "editor not found")
	}
	log.Errorf("editors: %v", err)
	return fiber.NewError(fiber.StatusInternalServerError, "could not complete the editor request")
}

// listEditorsHandler: GET /api/editors (localhost only)
func listEditorsHandler(c *fiber.Ctx) error {
	if err := extedit.Guard(c); err != nil {
		return err
	}
	list, err := EditorStatuses()
	if err != nil {
		return EditorError(err)
	}
	cfg, err := jobQueue.EditorConfig()
	if err != nil {
		return EditorError(err)
	}
	return c.JSON(fiber.Map{
		"editors": list, "default": cfg.Default,
		"terminal": cfg.Terminal, "default_terminal": extedit.DefaultTerminalLauncher(),
	})
}

// putEditorHandler: PUT /api/editors/:id {"name","command","args","mode"}
func putEditorHandler(c *fiber.Ctx) error {
	if err := extedit.Guard(c); err != nil {
		return err
	}
	var e queue.Editor
	if err := c.BodyParser(&e); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	e.ID = c.Params("id")
	saved, err := jobQueue.SaveEditor(e)
	if err != nil {
		return EditorError(err)
	}
	return c.JSON(saved)
}

// deleteEditorHandler: DELETE /api/editors/:id
func deleteEditorHandler(c *fiber.Ctx) error {
	if err := extedit.Guard(c); err != nil {
		return err
	}
	if err := jobQueue.DeleteEditor(c.Params("id")); err != nil {
		return EditorError(err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// putEditorSettingsHandler: PUT /api/editor_settings {"default","terminal"}
func putEditorSettingsHandler(c *fiber.Ctx) error {
	if err := extedit.Guard(c); err != nil {
		return err
	}
	var s queue.EditorSettings
	if err := c.BodyParser(&s); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := jobQueue.SetDefaultEditor(s.Default); err != nil {
		return EditorError(err)
	}
	if err := jobQueue.SetTerminalLauncher(s.Terminal); err != nil {
		return EditorError(err)
	}
	return c.JSON(s)
}

// LaunchEditorHandler opens a local editor on a script and answers, once the
// editor is closed, {"content": "..."} for inline text. Errors are JSON
// {"error": "..."}. It fails closed with 403 unless the request is direct
// localhost. Mounted at POST /api/editors/launch and POST /tools/edit-external.
func LaunchEditorHandler(c *fiber.Ctx) error {
	if err := extedit.Guard(c); err != nil {
		return jsonError(c, err)
	}
	var req extedit.Request
	if err := c.BodyParser(&req); err != nil {
		return jsonError(c, fiber.NewError(fiber.StatusBadRequest, "invalid request body"))
	}
	res, err := extedit.Launch(c.UserContext(), jobQueue, req)
	if err != nil {
		return jsonError(c, EditorError(err))
	}
	return c.JSON(res)
}

func jsonError(c *fiber.Ctx, err error) error {
	code, msg := fiber.StatusInternalServerError, "internal server error"
	if fe, ok := errors.AsType[*fiber.Error](err); ok {
		code, msg = fe.Code, fe.Message
	}
	return c.Status(code).JSON(fiber.Map{"error": msg})
}
