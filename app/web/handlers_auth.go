package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"nexussds.com/jobrunr/app/auth"
	"nexussds.com/jobrunr/app/queue"
)

// canSee reports whether the signed-in user has at least role r. Without the
// auth middleware (no principal) nothing is hidden.
func canSee(ctx context.Context, r auth.Role) bool {
	p := auth.FromContext(ctx)
	return p == nil || p.Can(r)
}

// csrfHeaders is the hx-headers value that makes htmx send the session's CSRF token.
func csrfHeaders(ctx context.Context) string {
	p := auth.FromContext(ctx)
	if p == nil || p.CSRF == "" {
		return "{}"
	}
	b, _ := json.Marshal(map[string]string{auth.CSRFHeader: p.CSRF})
	return string(b)
}

func queryEscape(s string) string { return url.QueryEscape(s) }

func secretPlaceholder(set bool) string {
	if set {
		return "(unchanged)"
	}
	return ""
}

// RegisterAuth mounts the sign-in, sign-out and authentication settings
// routes. Install svc.Middleware() before the routes it protects.
func RegisterAuth(app *fiber.App, svc *auth.Service) {
	h := &authHandlers{svc: svc}
	app.Get("/login", h.loginPage)
	app.Post("/login", h.loginSubmit)
	app.Post("/logout", h.logout)
	app.Get("/oidc/login", h.oidcLogin)
	app.Get("/oidc/callback", h.oidcCallback)
	app.Get("/security", h.securityPage)
	app.Post("/security", h.securitySave)
	app.Post("/security/discover", h.discover)
}

type authHandlers struct{ svc *auth.Service }

func (h *authHandlers) loginView(c *fiber.Ctx, errMsg string) LoginView {
	cfg := h.svc.Config()
	v := LoginView{Mode: cfg.Mode, Next: auth.SafeNext(c.FormValue("next", c.Query("next"))), Error: errMsg}
	if cfg.Mode == auth.ModeOIDC {
		v.Issuer = cfg.OIDC.Issuer
	} else {
		v.CSRF = auth.NewLoginCSRF(c)
	}
	return v
}

func (h *authHandlers) loginPage(c *fiber.Ctx) error {
	if h.svc.Mode() == auth.ModeNone || auth.PrincipalOf(c) != nil {
		return c.Redirect(auth.SafeNext(c.Query("next")), fiber.StatusSeeOther)
	}
	return render(c, LoginPage(h.loginView(c, "")))
}

func (h *authHandlers) startSession(c *fiber.Ctx, name string, role auth.Role, next string) error {
	h.svc.EndSession(c.Cookies(auth.SessionCookie)) // never reuse a pre-login session id
	token, err := h.svc.NewSession(name, role)
	if err != nil {
		log.Errorf("auth: could not create session: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not sign in")
	}
	auth.SetCookie(c, auth.SessionCookie, token, auth.SessionTTL)
	auth.SetCookie(c, auth.LoginCSRFCookie, "", 0)
	return c.Redirect(auth.SafeNext(next), fiber.StatusSeeOther)
}

func (h *authHandlers) loginSubmit(c *fiber.Ctx) error {
	if h.svc.Mode() != auth.ModeStatic {
		return c.Redirect("/login", fiber.StatusSeeOther)
	}
	if !auth.CSRFValid(c.Cookies(auth.LoginCSRFCookie), c.FormValue(auth.CSRFField)) {
		return render(c.Status(fiber.StatusForbidden), LoginPage(h.loginView(c, "The sign-in form expired; try again.")))
	}
	role, err := h.svc.LoginStatic(c.FormValue("password"), c.IP())
	switch err {
	case nil:
		return h.startSession(c, "static:"+role.String(), role, c.FormValue("next"))
	case auth.ErrThrottled:
		return render(c.Status(fiber.StatusTooManyRequests), LoginPage(h.loginView(c, err.Error())))
	}
	return render(c.Status(fiber.StatusUnauthorized), LoginPage(h.loginView(c, "Incorrect password.")))
}

func (h *authHandlers) logout(c *fiber.Ctx) error {
	h.svc.EndSession(c.Cookies(auth.SessionCookie))
	auth.SetCookie(c, auth.SessionCookie, "", 0)
	return c.Redirect("/login", fiber.StatusSeeOther)
}

func (h *authHandlers) oidcLogin(c *fiber.Ctx) error {
	if c.Method() == http.MethodGet && h.svc.Throttled(c.IP()) {
		return fiber.NewError(fiber.StatusTooManyRequests, auth.ErrThrottled.Error())
	}
	authURL, state, err := h.svc.OIDCStart(auth.BaseURL(c), c.Query("next"))
	if err != nil {
		return render(c.Status(fiber.StatusServiceUnavailable), LoginPage(h.loginView(c, err.Error())))
	}
	auth.SetCookie(c, auth.StateCookie, state, 10*time.Minute)
	return c.Redirect(authURL, fiber.StatusFound)
}

func (h *authHandlers) oidcCallback(c *fiber.Ctx) error {
	state := c.Cookies(auth.StateCookie)
	auth.SetCookie(c, auth.StateCookie, "", 0)
	fail := func(status int, msg string) error {
		h.svc.NoteFailure(c.IP())
		return render(c.Status(status), LoginPage(h.loginView(c, msg)))
	}
	if e := c.Query("error"); e != "" {
		return fail(fiber.StatusUnauthorized, "The identity provider refused the sign-in: "+e)
	}
	name, role, next, err := h.svc.OIDCFinish(c.UserContext(), c.Query("state"), state, c.Query("code"))
	switch {
	case err == auth.ErrNoRole:
		log.Warnf("auth: %s signed in but has no mapped role", name)
		return fail(fiber.StatusForbidden, err.Error())
	case err != nil:
		log.Warnf("auth: OIDC login failed: %v", err)
		return fail(fiber.StatusUnauthorized, "Sign-in failed: "+err.Error())
	}
	return h.startSession(c, name, role, next)
}

func (h *authHandlers) securityView(c *fiber.Ctx) SecurityView {
	cfg := h.svc.Config()
	v := SecurityView{
		Cfg: cfg, AdminSet: cfg.AdminHash != "", OperatorSet: cfg.OperatorHash != "", ViewerSet: cfg.ViewerHash != "",
		SecretSet: cfg.OIDC.ClientSecret != "", RedirectURL: h.svc.RedirectURL(auth.BaseURL(c)),
		Saved: c.Query("saved") == "1",
	}
	v.Cfg.AdminHash, v.Cfg.OperatorHash, v.Cfg.ViewerHash, v.Cfg.OIDC.ClientSecret = "", "", "", ""
	return v
}

func (h *authHandlers) securityPage(c *fiber.Ctx) error {
	return render(c, SecurityPage(h.securityView(c)))
}

func trim(c *fiber.Ctx, name string) string { return strings.TrimSpace(c.FormValue(name)) }

// securitySave applies the settings form on top of the stored configuration.
func (h *authHandlers) securitySave(c *fiber.Ctx) error {
	cfg := h.svc.Config()
	cfg.Mode = auth.Mode(trim(c, "mode"))
	if !cfg.Mode.Valid() {
		return flashError(c, fiber.StatusUnprocessableEntity, "Choose an authentication type")
	}

	// Static passwords: blank keeps the current one.
	plain := map[auth.Role]string{
		auth.RoleAdmin: c.FormValue("admin_password"), auth.RoleOperator: c.FormValue("operator_password"), auth.RoleViewer: c.FormValue("viewer_password"),
	}
	if err := h.applyPasswords(&cfg, plain, c.FormValue("clear_viewer") == "1"); err != nil {
		return flashError(c, fiber.StatusUnprocessableEntity, err.Error())
	}

	o := &cfg.OIDC
	o.Issuer, o.ClientID, o.RedirectURL = trim(c, "oidc_issuer"), trim(c, "oidc_client_id"), trim(c, "oidc_redirect_url")
	o.Scopes, o.Audience = trim(c, "oidc_scopes"), trim(c, "oidc_audience")
	o.AuthURL, o.TokenURL, o.JWKSURL, o.UserinfoURL = trim(c, "oidc_auth_url"), trim(c, "oidc_token_url"), trim(c, "oidc_jwks_url"), trim(c, "oidc_userinfo_url")
	o.RoleType, o.RoleAdmin, o.RoleOperator, o.RoleViewer = trim(c, "oidc_role_type"), trim(c, "oidc_role_admin"), trim(c, "oidc_role_operator"), trim(c, "oidc_role_viewer")
	o.AllowHS256 = c.FormValue("oidc_allow_hs256") == "1"
	if s := c.FormValue("oidc_client_secret"); s != "" {
		o.ClientSecret = s
	}
	if cfg.Mode == auth.ModeOIDC && o.Issuer != "" && (o.AuthURL == "" || o.TokenURL == "" || o.JWKSURL == "") {
		found, err := auth.Discover(c.UserContext(), *o)
		if err != nil {
			return flashError(c, fiber.StatusUnprocessableEntity, err.Error())
		}
		*o = found
	}
	if err := h.svc.Save(cfg, c.Cookies(auth.SessionCookie)); err != nil {
		return flashError(c, fiber.StatusUnprocessableEntity, err.Error())
	}
	log.Infof("auth: configuration changed to %q by %s", cfg.Mode, auth.PrincipalOf(c).SubmittedBy())
	if isHTMX(c) {
		c.Set("HX-Redirect", "/security?saved=1")
		return c.SendStatus(fiber.StatusNoContent)
	}
	return c.Redirect("/security?saved=1", fiber.StatusSeeOther)
}

// applyPasswords hashes new passwords into cfg and rejects duplicates, which
// would make a login ambiguous.
func (h *authHandlers) applyPasswords(cfg *auth.Config, plain map[auth.Role]string, clearViewer bool) error {
	hashes := map[auth.Role]*string{auth.RoleAdmin: &cfg.AdminHash, auth.RoleOperator: &cfg.OperatorHash, auth.RoleViewer: &cfg.ViewerHash}
	if clearViewer {
		cfg.ViewerHash = ""
	}
	for role, pw := range plain {
		if pw == "" {
			continue
		}
		hash, err := queue.HashPassword(pw)
		if err != nil {
			return err
		}
		*hashes[role] = hash
	}
	// A password may not equal another role's password.
	for role, pw := range plain {
		if pw == "" {
			continue
		}
		for other, hash := range hashes {
			if other != role && *hash != "" && plain[other] == "" && auth.PasswordMatches(*hash, pw) {
				return errDuplicatePassword
			}
			if other != role && plain[other] == pw {
				return errDuplicatePassword
			}
		}
	}
	return nil
}

var errDuplicatePassword = fiber.NewError(fiber.StatusUnprocessableEntity, "each role needs a different password")

// discover fills the endpoint fields from the issuer's .well-known document.
func (h *authHandlers) discover(c *fiber.Ctx) error {
	found, err := auth.Discover(c.UserContext(), auth.OIDCConfig{Issuer: trim(c, "oidc_issuer")})
	if err != nil {
		return flashError(c, fiber.StatusUnprocessableEntity, err.Error())
	}
	return render(c, OIDCEndpoints(found))
}
