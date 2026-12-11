package web

import (
	"errors"
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/backend/toolmanager"
	"nexussds.com/jobrunr/app/sqlrun"
)

func toolsPage(c *fiber.Ctx) error {
	files, err := toolmanager.ListToolFiles()
	if err != nil {
		log.Errorf("tools: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not list tool files")
	}
	return render(c, ToolsPage(files, c.Query("notice")))
}

// withEditors adds the Edit Script button setup to a tool form.
func withEditors(c *fiber.Ctx, f ToolForm) ToolForm {
	f.Editor = editorUI(c)
	return f
}

func toolNewPage(c *fiber.Ctx) error {
	return render(c, ToolFormPage(withEditors(c, withConnections(ToolForm{New: true, Mode: "command", Params: []ParamForm{}}))))
}

func toolEditPage(c *fiber.Ctx) error {
	tf, err := toolmanager.ReadToolFile(c.Params("name"))
	if err != nil {
		if errors.Is(err, toolmanager.ErrNotFound) || errors.Is(err, toolmanager.ErrInvalidName) {
			return fiber.NewError(fiber.StatusNotFound, "tool file not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return render(c, ToolFormPage(withEditors(c, withConnections(formFromToolFile(*tf)))))
}

// toolFromForm builds a tool definition from the posted form. Only the fields
// of the selected mode (command or script) are used.
func toolFromForm(c *fiber.Ctx) toolmanager.Tool {
	t := toolmanager.Tool{
		Title:            c.FormValue("title"),
		Timeout:          c.FormValue("timeout"),
		DisableImmediate: c.FormValue("disable_immediate") == "1",
	}
	// A script file replaces the text of the multi-line modes.
	file := strings.TrimSpace(c.FormValue("file"))
	text := func(field, ref *string, name string) {
		if file != "" {
			*ref = file
		} else {
			*field = c.FormValue(name)
		}
	}
	switch c.FormValue("mode") {
	case "sql":
		text(&t.SQL, &t.SQLFile, "sql")
		t.CSV = c.FormValue("csv") == "1"
		t.Connection = c.FormValue("connection")
	case "js":
		text(&t.JS, &t.JSFile, "js")
	case "mongosh":
		text(&t.Mongosh, &t.MongoshFile, "mongosh")
		t.Connection = c.FormValue("connection")
	case "lua":
		// Lua was removed; flag it so validation rejects it with a migration message.
		t.RemovedLua = "lua"
	case "script":
		text(&t.Script, &t.ScriptFile, "script")
		t.Shell = c.FormValue("shell")
	default:
		t.Command = c.FormValue("command")
	}
	t.Before, t.After, t.BeforeFile, t.AfterFile = eventFromForm(c, "before"), eventFromForm(c, "after"), eventFromForm(c, "onfile"), eventFromForm(c, "afterfile")
	post := c.Request().PostArgs()
	names, labels, options := post.PeekMulti("param_name"), post.PeekMulti("param_label"), post.PeekMulti("param_options")
	types, drivers := post.PeekMulti("param_type"), post.PeekMulti("param_driver")
	for i, n := range names {
		p := toolmanager.ToolParameter{ParamName: string(n), ParamOptions: map[string]string{}}
		if i < len(labels) {
			p.ParamLabel = string(labels[i])
		}
		if i < len(options) {
			p.ParamOptions = parseOptions(string(options[i]))
		}
		if i < len(types) {
			p.ParamType = string(types[i])
		}
		if i < len(drivers) {
			p.ParamDriver = string(drivers[i])
		}
		t.ToolParameters = append(t.ToolParameters, p)
	}
	return t
}

func toolCreate(c *fiber.Ctx) error {
	name := strings.TrimSpace(c.FormValue("name"))
	if err := toolmanager.WriteToolFile(name, toolFromForm(c), true); err != nil {
		return toolFileError(c, err)
	}
	if err := applySubmitPassword(c, name); err != nil {
		return toolFileError(c, err)
	}
	return toolSaved(c, name)
}

func toolUpdate(c *fiber.Ctx) error {
	name := c.Params("name")
	if err := toolmanager.WriteToolFile(name, toolFromForm(c), false); err != nil {
		return toolFileError(c, err)
	}
	if err := applySubmitPassword(c, name); err != nil {
		return toolFileError(c, err)
	}
	return toolSaved(c, name)
}

// applySubmitPassword sets (non-empty field) or removes (checkbox) the tool's
// submission password after the tool is saved; a blank field keeps the old one.
func applySubmitPassword(c *fiber.Ctx, name string) error {
	if pw := c.FormValue("submit_password"); pw != "" {
		return toolmanager.SetSubmitPassword(name, pw)
	}
	if c.FormValue("clear_submit_password") == "1" {
		return toolmanager.SetSubmitPassword(name, "")
	}
	return nil
}

func toolSaved(c *fiber.Ctx, name string) error {
	target := "/tools?notice=" + url.QueryEscape("Saved "+name+".tool.yaml")
	if isHTMX(c) {
		c.Set("HX-Redirect", target)
		return c.Status(fiber.StatusOK).Send(nil)
	}
	return c.Redirect(target, fiber.StatusSeeOther)
}

func toolDelete(c *fiber.Ctx) error {
	if err := toolmanager.DeleteToolFile(c.Params("name")); err != nil {
		return toolFileError(c, err)
	}
	return c.Status(fiber.StatusOK).Send(nil) // empty body: htmx removes the row
}

func toolFileError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, toolmanager.ErrNotFound):
		return flashError(c, fiber.StatusNotFound, err.Error())
	case errors.Is(err, toolmanager.ErrExists):
		return flashError(c, fiber.StatusConflict, err.Error())
	case errors.Is(err, toolmanager.ErrInvalidName), errors.Is(err, toolmanager.ErrInvalidTool):
		return flashError(c, fiber.StatusUnprocessableEntity, err.Error())
	}
	log.Errorf("tool files: %v", err)
	return flashError(c, fiber.StatusInternalServerError, "could not save tool file")
}

// withConnections adds the stored connection names to the tool form (and, for
// mongosh tools, the MongoDB ones).
func withConnections(f ToolForm) ToolForm {
	if list, err := backend.Queue().ListConnections(); err == nil {
		for _, c := range list {
			f.Connections = append(f.Connections, c.Name)
			if d, _ := sqlrun.NormalizeDriver(c.Driver); d == sqlrun.DriverMongoDB {
				f.MongoConnections = append(f.MongoConnections, c.Name)
			}
		}
	}
	return f
}

// eventFromForm reads an event script editor (fields <name>_lang, _script and
// _file). A script file replaces the text.
func eventFromForm(c *fiber.Ctx, name string) toolmanager.EventScript {
	e := toolmanager.EventScript{Lang: c.FormValue(name + "_lang")}
	if file := strings.TrimSpace(c.FormValue(name + "_file")); file != "" {
		e.File = file
	} else {
		e.Script = c.FormValue(name + "_script")
	}
	return e
}
