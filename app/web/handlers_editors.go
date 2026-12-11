package web

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/extedit"
	"nexussds.com/jobrunr/app/queue"
)

// editorUI is what script editors need to show Edit Script buttons. It is the
// zero value (buttons hidden) unless the request is direct localhost.
func editorUI(c *fiber.Ctx) EditorUI {
	if !extedit.DirectLocalhost(c) {
		return EditorUI{}
	}
	ui := EditorUI{Enabled: true, Editors: []EditorChoice{}}
	list, err := backend.Queue().ListEditors()
	if err != nil {
		return EditorUI{}
	}
	for _, e := range list {
		ui.Editors = append(ui.Editors, EditorChoice{ID: e.ID, Name: e.Name, Command: e.Command, Mode: e.Mode})
	}
	if cfg, err := backend.Queue().EditorConfig(); err == nil {
		for _, e := range ui.Editors {
			if e.ID == cfg.Default {
				ui.Default = cfg.Default
			}
		}
	}
	return ui
}

// editorsView builds the settings card, or nil when external editors are not
// available for this request (the card is then not shown at all).
func editorsView(c *fiber.Ctx, editing string) (*EditorsView, error) {
	if !extedit.DirectLocalhost(c) {
		return nil, nil
	}
	list, err := backend.EditorStatuses()
	if err != nil {
		return nil, err
	}
	cfg, err := backend.Queue().EditorConfig()
	if err != nil {
		return nil, err
	}
	return &EditorsView{Editors: list, Default: cfg.Default, Terminal: cfg.Terminal, DefaultTerminal: extedit.DefaultTerminalLauncher(), Editing: editing}, nil
}

// editorsGuard answers 403 (as a flash message) unless the request is direct
// localhost; the handler must then return err without doing anything else.
func editorsGuard(c *fiber.Ctx) (ok bool, err error) {
	if gerr := extedit.Guard(c); gerr != nil {
		msg := gerr.Error()
		if fe, isFiber := errors.AsType[*fiber.Error](gerr); isFiber {
			msg = fe.Message
		}
		return false, flashError(c, fiber.StatusForbidden, msg)
	}
	return true, nil
}

// editorsSection renders the card body after a change.
func editorsSection(c *fiber.Ctx, editing string) error {
	v, err := editorsView(c, editing)
	if err != nil || v == nil {
		return flashError(c, fiber.StatusInternalServerError, "could not load editors")
	}
	return render(c, EditorsSection(*v))
}

func editorError(c *fiber.Ctx, err error) error {
	fe, ok := errors.AsType[*fiber.Error](backend.EditorError(err))
	if !ok {
		return flashError(c, fiber.StatusInternalServerError, "could not save editor")
	}
	return flashError(c, fe.Code, fe.Message)
}

func editorFromForm(c *fiber.Ctx, id string) queue.Editor {
	return queue.Editor{ID: id, Name: c.FormValue("name"), Command: c.FormValue("command"), Args: c.FormValue("args"), Mode: c.FormValue("mode")}
}

func editorCreate(c *fiber.Ctx) error {
	if ok, err := editorsGuard(c); !ok {
		return err
	}
	id := c.FormValue("id")
	if _, err := backend.Queue().GetEditor(id); err == nil {
		return flashError(c, fiber.StatusUnprocessableEntity, "an editor with the ID "+id+" already exists; edit it instead")
	}
	if _, err := backend.Queue().SaveEditor(editorFromForm(c, id)); err != nil {
		return editorError(c, err)
	}
	return editorsSection(c, "")
}

func editorEditPage(c *fiber.Ctx) error {
	if ok, err := editorsGuard(c); !ok {
		return err
	}
	return editorsSection(c, c.Params("id"))
}

func editorRowView(c *fiber.Ctx) error {
	if ok, err := editorsGuard(c); !ok {
		return err
	}
	return editorsSection(c, "")
}

func editorUpdate(c *fiber.Ctx) error {
	if ok, err := editorsGuard(c); !ok {
		return err
	}
	id := c.Params("id")
	if _, err := backend.Queue().GetEditor(id); err != nil {
		return editorError(c, err)
	}
	if _, err := backend.Queue().SaveEditor(editorFromForm(c, id)); err != nil {
		return editorError(c, err)
	}
	return editorsSection(c, "")
}

func editorDelete(c *fiber.Ctx) error {
	if ok, err := editorsGuard(c); !ok {
		return err
	}
	if err := backend.Queue().DeleteEditor(c.Params("id")); err != nil {
		return editorError(c, err)
	}
	return editorsSection(c, "")
}

// editorSettingsUpdate saves the default editor and the terminal launcher.
func editorSettingsUpdate(c *fiber.Ctx) error {
	if ok, err := editorsGuard(c); !ok {
		return err
	}
	q := backend.Queue()
	if err := q.SetDefaultEditor(c.FormValue("default")); err != nil {
		return editorError(c, err)
	}
	if err := q.SetTerminalLauncher(c.FormValue("terminal")); err != nil {
		return editorError(c, err)
	}
	return editorsSection(c, "")
}
