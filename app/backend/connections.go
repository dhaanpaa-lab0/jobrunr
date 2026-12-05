package backend

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"nexussds.com/jobrunr/app/queue"
)

// GET /api/connections -> stored connections without passwords
func listConnectionsHandler(ctx *fiber.Ctx) error {
	list, err := jobQueue.ListConnections()
	if err != nil {
		log.Errorf("list connections failed: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not list connections")
	}
	out := make([]queue.PublicConnection, len(list))
	for i, c := range list {
		out[i] = c.Public()
	}
	return ctx.JSON(out)
}

// PUT /api/connections/:name {"host","port","database","user","password","sslmode"}
// An empty password on an existing connection keeps the stored one.
func putConnectionHandler(ctx *fiber.Ctx) error {
	var c queue.Connection
	if err := ctx.BodyParser(&c); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	c.Name = ctx.Params("name")
	if err := jobQueue.SaveConnection(c, true); err != nil {
		if errors.Is(err, queue.ErrInvalidConnName) || errors.Is(err, queue.ErrInvalidConn) {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
		log.Errorf("save connection failed: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not save connection")
	}
	return ctx.JSON(c.Public())
}

// DELETE /api/connections/:name
func deleteConnectionHandler(ctx *fiber.Ctx) error {
	if err := jobQueue.DeleteConnection(ctx.Params("name")); err != nil {
		log.Errorf("delete connection failed: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not delete connection")
	}
	return ctx.SendStatus(fiber.StatusNoContent)
}
