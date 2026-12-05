package backend

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"nexussds.com/jobrunr/app/backend/toolmanager"
)

func toolFileError(ctx *fiber.Ctx, err error) error {
	status := fiber.StatusInternalServerError
	switch {
	case errors.Is(err, toolmanager.ErrNotFound):
		status = fiber.StatusNotFound
	case errors.Is(err, toolmanager.ErrExists):
		status = fiber.StatusConflict
	case errors.Is(err, toolmanager.ErrInvalidName), errors.Is(err, toolmanager.ErrInvalidTool):
		status = fiber.StatusBadRequest
	}
	return ctx.Status(status).JSON(fiber.Map{"error": err.Error()})
}

func listToolFilesHandler(ctx *fiber.Ctx) error {
	files, err := toolmanager.ListToolFiles()
	if err != nil {
		return toolFileError(ctx, err)
	}
	return ctx.JSON(files)
}

func getToolFileHandler(ctx *fiber.Ctx) error {
	tf, err := toolmanager.ReadToolFile(ctx.Params("name"))
	if err != nil {
		return toolFileError(ctx, err)
	}
	return ctx.JSON(tf)
}

// POST /api/tool_files creates; PUT /api/tool_files/:name updates.
func createToolFileHandler(ctx *fiber.Ctx) error {
	var body toolmanager.ToolFile
	if err := ctx.BodyParser(&body); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid JSON"})
	}
	if err := toolmanager.WriteToolFile(body.Name, body.Tool, true); err != nil {
		return toolFileError(ctx, err)
	}
	return ctx.Status(fiber.StatusCreated).JSON(fiber.Map{"name": body.Name})
}

func updateToolFileHandler(ctx *fiber.Ctx) error {
	var body toolmanager.Tool
	if err := ctx.BodyParser(&body); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid JSON"})
	}
	if err := toolmanager.WriteToolFile(ctx.Params("name"), body, false); err != nil {
		return toolFileError(ctx, err)
	}
	return ctx.JSON(fiber.Map{"name": ctx.Params("name")})
}

func deleteToolFileHandler(ctx *fiber.Ctx) error {
	if err := toolmanager.DeleteToolFile(ctx.Params("name")); err != nil {
		return toolFileError(ctx, err)
	}
	return ctx.SendStatus(fiber.StatusNoContent)
}

// GET /api/global_hooks -> {"before":{lang,script,file},"after":{...}}
// The scripts run around every tool; see toolmanager.GlobalHooks.
func getGlobalHooksHandler(ctx *fiber.Ctx) error {
	g, err := toolmanager.ReadGlobalHooks()
	if err != nil {
		return toolFileError(ctx, err)
	}
	return ctx.JSON(g)
}

// PUT /api/global_hooks with the same body replaces both scripts; an empty
// script removes it.
func putGlobalHooksHandler(ctx *fiber.Ctx) error {
	var g toolmanager.GlobalHooks
	if err := ctx.BodyParser(&g); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := toolmanager.WriteGlobalHooks(g); err != nil {
		return toolFileError(ctx, err)
	}
	return getGlobalHooksHandler(ctx)
}
