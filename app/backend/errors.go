package backend

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// ErrorHandler is the Fiber error handler: errors on /api/ routes are sent as
// {"error":"..."}, everything else (the HTML UI) keeps Fiber's plain-text default.
func ErrorHandler(c *fiber.Ctx, err error) error {
	if !strings.HasPrefix(c.Path(), "/api/") {
		return fiber.DefaultErrorHandler(c, err)
	}
	code, msg := fiber.StatusInternalServerError, "internal server error"
	var fe *fiber.Error
	if errors.As(err, &fe) {
		code, msg = fe.Code, fe.Message
	}
	return c.Status(code).JSON(fiber.Map{"error": msg})
}
