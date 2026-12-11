// Package extedit launches local editors (nvim, vim, VS Code, ...) for scripts
// edited in the web UI. It only works when Job Runner is reached directly on
// localhost, never through a reverse proxy or from another machine.
package extedit

import (
	"net"
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v2"
	"nexussds.com/jobrunr/app/config"
)

// proxyHeaders reveal a reverse proxy in front of the server.
var proxyHeaders = []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded", "X-Real-IP"}

// PeerIP is the TCP peer address of the request. Tests replace it, because
// fiber's in-memory test connection reports 0.0.0.0.
var PeerIP = func(c *fiber.Ctx) net.IP { return c.Context().RemoteIP() }

// DirectLocalhost reports whether the request may use external editors: the
// feature is not disabled, the configured public URL (if any) is a loopback
// address, no reverse-proxy header is present, the TCP peer is a loopback
// address and the Host header names localhost.
func DirectLocalhost(c *fiber.Ctx) bool {
	if config.DisableExternalEditor() {
		return false
	}
	if pu := config.PublicURL(); pu != "" && !loopbackURL(pu) {
		return false
	}
	for _, h := range proxyHeaders {
		if c.Get(h) != "" {
			return false
		}
	}
	if ip := PeerIP(c); ip == nil || !ip.IsLoopback() {
		return false
	}
	return loopbackHost(hostOnly(c.Get(fiber.HeaderHost)))
}

// Guard fails closed with 403 unless DirectLocalhost.
func Guard(c *fiber.Ctx) error {
	if DirectLocalhost(c) {
		return nil
	}
	msg := "external editors are only available when Job Runner is opened directly on localhost (not through a reverse proxy or from another machine)"
	if config.DisableExternalEditor() {
		msg = "external editors are disabled on this server"
	}
	return fiber.NewError(fiber.StatusForbidden, msg)
}

func hostOnly(h string) string {
	h = strings.TrimSpace(h)
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return strings.Trim(h, "[]")
}

func loopbackHost(h string) bool {
	switch strings.ToLower(h) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func loopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && loopbackHost(u.Hostname())
}
