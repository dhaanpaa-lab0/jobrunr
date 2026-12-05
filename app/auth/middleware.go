package auth

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"nexussds.com/jobrunr/app/config"
)

const (
	// SessionCookie holds the session token.
	SessionCookie = "jobrunr_session"
	// CSRFHeader carries the CSRF token on unsafe requests (htmx sends it automatically).
	CSRFHeader = "X-CSRF-Token"
	// CSRFField is the form-field alternative for plain HTML forms.
	CSRFField = "csrf_token"
	// LoginCSRFCookie is the pre-login double-submit token for the login form.
	LoginCSRFCookie = "jobrunr_login_csrf"
	// StateCookie binds an OIDC login to the browser that started it.
	StateCookie = "jobrunr_oidc_state"
)

const localsKey = "jobrunr.principal"

// PrincipalOf returns the request's principal (set by the middleware).
func PrincipalOf(c *fiber.Ctx) *Principal {
	p, _ := c.Locals(localsKey).(*Principal)
	return p
}

func isUnsafe(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// Middleware authenticates every request, applies the per-route minimum role
// and, for cookie sessions, CSRF checks. Register it before the routes.
func (s *Service) Middleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		path, method := c.Path(), c.Method()
		role, public, _ := Required(method, path)
		cfg := s.Config()

		if cfg.Mode == ModeNone {
			return s.proceed(c, &Principal{Name: "anonymous", Role: RoleAdmin, Via: "none"})
		}
		// Unsafe requests must come from this site, whatever the credential:
		// browsers always send Origin on cross-site POSTs.
		if isUnsafe(method) && !sameOrigin(c) {
			return deny(c, http.StatusForbidden, "cross-site request refused")
		}
		p, authErr := s.authenticate(c, cfg)
		if public {
			if p != nil { // lets the login page know about an existing session
				c.Locals(localsKey, p)
			}
			return c.Next()
		}
		if p == nil {
			// Job submission with only a tool password carries no identity; the
			// handler checks the tool's password and refuses everything else.
			if method == http.MethodPost && path == "/api/jobs" && authErr == "" {
				return s.proceed(c, &Principal{Name: "tool-password", Via: "anonymous"})
			}
			return unauthenticated(c, authErr)
		}
		if p.Via == "session" && isUnsafe(method) {
			got := c.Get(CSRFHeader)
			if got == "" {
				got = c.FormValue(CSRFField)
			}
			if !CSRFValid(p.CSRF, got) {
				return deny(c, http.StatusForbidden, "CSRF token missing or invalid; reload the page")
			}
		}
		if p.Role < role {
			return deny(c, http.StatusForbidden, "your role ("+p.Role.String()+") is not allowed to do this; "+role.String()+" is required")
		}
		return s.proceed(c, p)
	}
}

func (s *Service) proceed(c *fiber.Ctx, p *Principal) error {
	c.Locals(localsKey, p)
	c.SetUserContext(WithPrincipal(c.UserContext(), p))
	return c.Next()
}

// authenticate finds the caller's credentials: Bearer JWT (OIDC), Basic with a
// shared password (static), or the session cookie. A non-empty message means
// credentials were sent but are wrong.
func (s *Service) authenticate(c *fiber.Ctx, cfg Config) (*Principal, string) {
	if h := c.Get(fiber.HeaderAuthorization); h != "" {
		scheme, cred, _ := strings.Cut(h, " ")
		cred = strings.TrimSpace(cred)
		switch strings.ToLower(scheme) {
		case "bearer":
			if cfg.Mode != ModeOIDC {
				return nil, "bearer tokens are only accepted with OIDC authentication"
			}
			if s.Throttled(c.IP()) {
				return nil, ErrThrottled.Error()
			}
			p, err := s.VerifyBearer(c.UserContext(), cred)
			if err != nil {
				s.NoteFailure(c.IP())
				return nil, "invalid bearer token"
			}
			return p, ""
		case "basic":
			if cfg.Mode != ModeStatic {
				return nil, "password authentication is not enabled"
			}
			raw, err := base64.StdEncoding.DecodeString(cred)
			_, pw, ok := strings.Cut(string(raw), ":") // the user name is ignored
			if err != nil || !ok {
				return nil, "malformed Basic credentials"
			}
			role, err := s.LoginStatic(pw, c.IP())
			if err != nil {
				return nil, err.Error()
			}
			return &Principal{Name: "static:" + role.String(), Role: role, Via: "basic"}, ""
		}
		return nil, "unsupported Authorization scheme"
	}
	if tok := c.Cookies(SessionCookie); tok != "" {
		if sess, ok := s.Lookup(tok); ok {
			return &Principal{Name: sess.Name, Role: sess.Role, Via: "session", CSRF: sess.CSRF}, ""
		}
	}
	return nil, ""
}

func wantsJSON(c *fiber.Ctx) bool {
	return strings.HasPrefix(c.Path(), "/api/") || strings.Contains(c.Get(fiber.HeaderAccept), "application/json")
}

func unauthenticated(c *fiber.Ctx, msg string) error {
	if msg == "" {
		msg = "authentication required"
	}
	switch {
	case wantsJSON(c):
		c.Set(fiber.HeaderWWWAuthenticate, `Bearer realm="jobrunr"`)
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": msg})
	case c.Get("HX-Request") == "true":
		c.Set("HX-Redirect", "/login")
		return c.SendStatus(http.StatusUnauthorized)
	case c.Method() == http.MethodGet:
		return c.Redirect("/login?next="+url.QueryEscape(c.OriginalURL()), http.StatusFound)
	}
	return c.Status(http.StatusUnauthorized).SendString(msg)
}

func deny(c *fiber.Ctx, status int, msg string) error {
	switch {
	case wantsJSON(c):
		return c.Status(status).JSON(fiber.Map{"error": msg})
	case c.Get("HX-Request") == "true":
		c.Set("HX-Retarget", "#flash")
		c.Set("HX-Reswap", "innerHTML")
		c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
		return c.Status(status).SendString(`<div class="alert alert-danger">` + htmlEscape(msg) + `</div>`)
	}
	return c.Status(status).SendString(msg)
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;").Replace(s)
}

// sameOrigin accepts requests without an Origin header (non-browser clients)
// and requests whose Origin is this server (Host, forwarded host or the
// configured public URL).
func sameOrigin(c *fiber.Ctx) bool {
	origin := c.Get(fiber.HeaderOrigin)
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	ok := []string{c.Get(fiber.HeaderHost), c.Get(fiber.HeaderXForwardedHost)}
	if pu, err := url.Parse(config.PublicURL()); err == nil && pu.Host != "" {
		ok = append(ok, pu.Host)
	}
	for _, h := range ok {
		if h != "" && strings.EqualFold(h, u.Host) {
			return true
		}
	}
	return false
}

// IsSecure reports whether cookies should carry the Secure flag.
func IsSecure(c *fiber.Ctx) bool {
	if strings.HasPrefix(config.PublicURL(), "https://") {
		return true
	}
	return c.Protocol() == "https" || strings.EqualFold(c.Get(fiber.HeaderXForwardedProto), "https")
}

// SetCookie sets an HttpOnly, SameSite=Lax cookie (Secure over https).
func SetCookie(c *fiber.Ctx, name, value string, ttl time.Duration) {
	ck := &fiber.Cookie{
		Name: name, Value: value, Path: "/", HTTPOnly: true, SameSite: "Lax",
		Secure: IsSecure(c),
	}
	if ttl > 0 {
		ck.Expires = time.Now().Add(ttl)
		ck.MaxAge = int(ttl / time.Second)
	} else {
		ck.Expires = time.Unix(0, 0)
		ck.MaxAge = -1
	}
	c.Cookie(ck)
}

// BaseURL is the externally visible root URL of this server.
func BaseURL(c *fiber.Ctx) string {
	if u := config.PublicURL(); u != "" {
		return u
	}
	scheme := "http"
	if IsSecure(c) {
		scheme = "https"
	}
	host := c.Get(fiber.HeaderHost)
	if host == "" {
		host = c.Hostname()
	}
	return scheme + "://" + host
}

// NewLoginCSRF issues the pre-login CSRF token (double-submit cookie) and returns it.
func NewLoginCSRF(c *fiber.Ctx) string {
	t := randomToken(24)
	SetCookie(c, LoginCSRFCookie, t, 30*time.Minute)
	return t
}
