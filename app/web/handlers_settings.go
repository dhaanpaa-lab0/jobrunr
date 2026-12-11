package web

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/queue"
)

func settingsPage(c *fiber.Ctx) error {
	settings, err := backend.Queue().ListSettings()
	if err != nil {
		log.Errorf("settings: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not load settings")
	}
	editors, err := editorsView(c, "")
	if err != nil {
		log.Errorf("settings: editors: %v", err)
		editors = nil
	}
	return render(c, SettingsPage(settings, editors))
}

func settingsCreate(c *fiber.Ctx) error {
	q := backend.Queue()
	if err := q.SetSetting(c.FormValue("key"), c.FormValue("value")); err != nil {
		return settingError(c, err)
	}
	settings, err := q.ListSettings()
	if err != nil {
		return flashError(c, fiber.StatusInternalServerError, "could not load settings")
	}
	return render(c, SettingsRows(settings))
}

func settingRow(c *fiber.Ctx) error {
	v, err := backend.Queue().GetSetting(c.Params("key"))
	if err != nil {
		return settingError(c, err)
	}
	return render(c, SettingRow(queue.Setting{Key: c.Params("key"), Value: v}))
}

func settingEditRow(c *fiber.Ctx) error {
	v, err := backend.Queue().GetSetting(c.Params("key"))
	if err != nil {
		return settingError(c, err)
	}
	return render(c, SettingEditRow(queue.Setting{Key: c.Params("key"), Value: v}))
}

func settingUpdate(c *fiber.Ctx) error {
	s := queue.Setting{Key: c.Params("key"), Value: c.FormValue("value")}
	if err := backend.Queue().SetSetting(s.Key, s.Value); err != nil {
		return settingError(c, err)
	}
	return render(c, SettingRow(s))
}

func settingDelete(c *fiber.Ctx) error {
	if err := backend.Queue().DeleteSetting(c.Params("key")); err != nil {
		return settingError(c, err)
	}
	return c.Status(fiber.StatusOK).Send(nil) // empty body: htmx removes the row
}

func settingError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, queue.ErrInvalidKey), errors.Is(err, queue.ErrValueTooLong):
		return flashError(c, fiber.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, queue.ErrNotFound):
		return flashError(c, fiber.StatusNotFound, "setting not found")
	}
	log.Errorf("settings: %v", err)
	return flashError(c, fiber.StatusInternalServerError, "could not save setting")
}
