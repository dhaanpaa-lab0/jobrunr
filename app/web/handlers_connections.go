package web

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/queue"
)

// connectionsPage lists stored connections; ?edit=name loads one into the form.
func connectionsPage(c *fiber.Ctx) error {
	list, err := backend.Queue().ListConnections()
	if err != nil {
		log.Errorf("connections: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not load connections")
	}
	form := ConnectionForm{Driver: "postgres", Port: "5432", SSLMode: "prefer"}
	for _, conn := range list {
		if conn.Name == c.Query("edit") {
			form = ConnectionForm{Editing: true, Name: conn.Name, Driver: conn.Driver, Host: conn.Host, Database: conn.Database,
				User: conn.User, SSLMode: conn.SSLMode, AuthSource: conn.AuthSource, OSAuth: conn.OSAuth, PasswordSet: conn.Password != ""}
			if conn.Port > 0 {
				form.Port = strconv.Itoa(conn.Port)
			}
		}
	}
	source, canRekey := backend.Queue().KeyInfo()
	return render(c, ConnectionsPage(list, form, c.Query("notice"), KeyStatus{Source: source, CanRekey: canRekey}))
}

// connectionSave creates or updates a connection. A blank password keeps the
// stored one, so editing never requires re-entering it.
func connectionSave(c *fiber.Ctx) error {
	conn := queue.Connection{
		Name:       c.FormValue("name"),
		Driver:     c.FormValue("driver"),
		Host:       c.FormValue("host"),
		Database:   c.FormValue("database"),
		User:       c.FormValue("user"),
		Password:   c.FormValue("password"),
		SSLMode:    c.FormValue("sslmode"),
		AuthSource: c.FormValue("auth_source"),
		OSAuth:     c.FormValue("os_auth") != "",
	}
	if p := strings.TrimSpace(c.FormValue("port")); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			return flashError(c, fiber.StatusUnprocessableEntity, "port must be a number")
		}
		conn.Port = n
	}
	if err := backend.Queue().SaveConnection(conn, true); err != nil {
		if errors.Is(err, queue.ErrInvalidConnName) || errors.Is(err, queue.ErrInvalidConn) {
			return flashError(c, fiber.StatusUnprocessableEntity, err.Error())
		}
		log.Errorf("connections: %v", err)
		return flashError(c, fiber.StatusInternalServerError, "could not save connection")
	}
	target := "/connections?notice=" + url.QueryEscape("Saved connection "+strings.TrimSpace(conn.Name))
	if isHTMX(c) {
		c.Set("HX-Redirect", target)
		return c.Status(fiber.StatusOK).Send(nil)
	}
	return c.Redirect(target, fiber.StatusSeeOther)
}

func connectionDelete(c *fiber.Ctx) error {
	if err := backend.Queue().DeleteConnection(c.Params("name")); err != nil {
		log.Errorf("connections: %v", err)
		return flashError(c, fiber.StatusInternalServerError, "could not delete connection")
	}
	return c.Status(fiber.StatusOK).Send(nil) // empty body: htmx removes the row
}

// keyExport reveals the encryption key so it can be set as JOBRUNR_SECRET_KEY.
// It is a POST (CSRF protected, never cached or prefetched) and admin only.
func keyExport(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	return render(c, KeyExport(backend.Queue().ExportKey()))
}

// keyRekey replaces the key with a new random one and re-encrypts every password.
func keyRekey(c *fiber.Ctx) error {
	if err := backend.Queue().Rekey(); err != nil {
		log.Errorf("connections: rekey: %v", err)
		return flashError(c, fiber.StatusUnprocessableEntity, "could not rekey: "+err.Error())
	}
	target := "/connections?notice=" + url.QueryEscape("Encryption key replaced and all connection passwords re-encrypted. Export the new key if you keep it in JOBRUNR_SECRET_KEY.")
	if isHTMX(c) {
		c.Set("HX-Redirect", target)
		return c.Status(fiber.StatusOK).Send(nil)
	}
	return c.Redirect(target, fiber.StatusSeeOther)
}
