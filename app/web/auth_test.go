package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"nexussds.com/jobrunr/app/auth"
	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/backend/toolmanager"
	"nexussds.com/jobrunr/app/queue"
)

type client struct {
	t       *testing.T
	app     *fiber.App
	cookies map[string]string
	csrf    string
}

func (c *client) send(method, path string, form url.Values, hdr map[string]string) resp {
	c.t.Helper()
	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	for k, v := range c.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := c.app.Test(req, -1)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	for _, ck := range res.Cookies() {
		if ck.MaxAge < 0 || ck.Value == "" {
			delete(c.cookies, ck.Name)
		} else {
			c.cookies[ck.Name] = ck.Value
		}
	}
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, res.Header, string(b)}
}

var csrfRe = regexp.MustCompile(`&#34;X-CSRF-Token&#34;:&#34;([^&]+)&#34;`)

// login signs in with the static password through the real form.
func (c *client) login(pw string) resp {
	c.t.Helper()
	page := c.send("GET", "/login", nil, nil)
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(page.body)
	if m == nil {
		c.t.Fatalf("no login csrf token: %s", page.body)
	}
	r := c.send("POST", "/login", url.Values{"password": {pw}, "csrf_token": {m[1]}}, nil)
	if r.status == 303 {
		home := c.send("GET", "/", nil, nil)
		if m := csrfRe.FindStringSubmatch(home.body); m != nil {
			c.csrf = m[1]
		}
	}
	return r
}

func (c *client) htmx(method, path string, form url.Values) resp {
	return c.send(method, path, form, map[string]string{"HX-Request": "true", auth.CSRFHeader: c.csrf})
}

func securedApp(t *testing.T) (*client, *auth.Service) {
	t.Helper()
	app, svc := newAppAuth(t, true)
	hash := func(pw string) string {
		h, err := queue.HashPassword(pw)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	if err := svc.Save(auth.Config{Mode: auth.ModeStatic, AdminHash: hash("admin-pass"), OperatorHash: hash("operator-pass"), ViewerHash: hash("viewer-pass")}, ""); err != nil {
		t.Fatal(err)
	}
	return &client{t: t, app: app, cookies: map[string]string{}}, svc
}

func TestEveryRouteHasAnExplicitRole(t *testing.T) {
	app, _ := newAppAuth(t, true)
	paramRe := regexp.MustCompile(`:[A-Za-z]+`)
	for _, r := range app.GetRoutes() {
		// HEAD mirrors GET; Fiber also lists Use() middleware under every method.
		if r.Method == "HEAD" || r.Path == "/static" || (r.Path == "/" && r.Method != "GET") {
			continue
		}
		path := paramRe.ReplaceAllString(r.Path, "x")
		if _, _, explicit := auth.Required(r.Method, path); !explicit {
			t.Errorf("%s %s has no explicit role rule (would default to admin)", r.Method, r.Path)
		}
	}
}

func TestAuthNoneIsOpenAndRecordsAnonymous(t *testing.T) {
	app, _ := newAppAuth(t, true) // default config: auth off
	c := &client{t: t, app: app, cookies: map[string]string{}}
	if r := c.send("GET", "/settings", nil, nil); r.status != 200 {
		t.Fatalf("settings: %d", r.status)
	}
	r := c.send("POST", "/api/jobs", nil, map[string]string{"Content-Type": "application/json"})
	if r.status == 401 || r.status == 403 {
		t.Fatalf("api blocked with auth off: %d", r.status)
	}
	j, err := backend.EnqueueTool("echo", map[string]interface{}{"who": "x"}, backend.SubmitOptions(nil, backend.EnqueueOptions{}))
	if err != nil || j.SubmittedBy != "anonymous" {
		t.Fatalf("job = %+v, %v", j, err)
	}
}

func TestStaticLoginRolesAndCSRF(t *testing.T) {
	c, _ := securedApp(t)

	// Unauthenticated: pages redirect, htmx and API get 401.
	if r := c.send("GET", "/", nil, nil); r.status != 302 || !strings.HasPrefix(r.header.Get("Location"), "/login?next=") {
		t.Fatalf("anonymous page: %d %s", r.status, r.header.Get("Location"))
	}
	if r := c.send("GET", "/api/jobs", nil, nil); r.status != 401 {
		t.Fatalf("anonymous api: %d", r.status)
	}
	if r := c.send("GET", "/static/app.css", nil, nil); r.status != 200 {
		t.Fatalf("static must stay public: %d", r.status)
	}
	if r := c.login("nope"); r.status != 401 {
		t.Fatalf("bad password: %d", r.status)
	}
	// The login form needs its own CSRF token.
	if r := c.send("POST", "/login", url.Values{"password": {"admin-pass"}}, nil); r.status != 403 {
		t.Fatalf("login without csrf: %d", r.status)
	}

	// Viewer: history only.
	if r := c.login("viewer-pass"); r.status != 303 {
		t.Fatalf("viewer login: %d", r.status)
	}
	for path, want := range map[string]int{"/": 200, "/history/rows": 200, "/api/jobs": 200, "/run": 403, "/files": 403, "/settings": 403, "/tools": 403, "/security": 403, "/api/settings": 403} {
		if r := c.send("GET", path, nil, nil); r.status != want {
			t.Errorf("viewer GET %s = %d, want %d", path, r.status, want)
		}
	}
	home := c.send("GET", "/", nil, nil)
	if strings.Contains(home.body, `href="/settings"`) || !strings.Contains(home.body, "Sign out") {
		t.Errorf("navbar not filtered for viewer: %s", home.body)
	}
	// CSRF: a state-changing request without the token is refused, with it the role rules apply.
	if r := c.send("POST", "/run/queue", url.Values{"tool": {"echo"}}, map[string]string{"HX-Request": "true"}); r.status != 403 || !strings.Contains(r.body, "CSRF") {
		t.Errorf("missing csrf: %d %q", r.status, r.body)
	}
	if r := c.htmx("POST", "/run/queue", url.Values{"tool": {"echo"}}); r.status != 403 || !strings.Contains(r.body, "viewer") {
		t.Errorf("viewer queue: %d %q", r.status, r.body)
	}
	if r := c.htmx("POST", "/logout", nil); r.status != 303 {
		t.Fatalf("logout: %d", r.status)
	}
	if r := c.send("GET", "/", nil, nil); r.status != 302 {
		t.Fatalf("still signed in after logout: %d", r.status)
	}

	// Operator: runs jobs and manages files, no admin pages.
	if r := c.login("operator-pass"); r.status != 303 {
		t.Fatalf("operator login: %d", r.status)
	}
	if r := c.htmx("POST", "/run/queue", url.Values{"tool": {"echo"}, "arg.who": {"x"}}); r.status != 200 {
		t.Fatalf("operator queue: %d %q", r.status, r.body)
	}
	for path, want := range map[string]int{"/run": 200, "/files": 200, "/settings": 403, "/connections": 403, "/hooks": 403, "/api/available_tools": 200, "/api/tool_files": 403} {
		if r := c.send("GET", path, nil, nil); r.status != want {
			t.Errorf("operator GET %s = %d, want %d", path, r.status, want)
		}
	}
	jobs, _ := backend.Queue().List(10)
	if len(jobs) != 1 || jobs[0].SubmittedBy != "static:operator" {
		t.Fatalf("submitted_by not recorded: %+v", jobs)
	}
	if r := c.send("GET", "/", nil, nil); !strings.Contains(r.body, "static:operator") {
		t.Errorf("history does not show the submitter")
	}
	// A cross-site POST is refused even with a valid session and token.
	if r := c.send("POST", "/run/queue", url.Values{"tool": {"echo"}}, map[string]string{auth.CSRFHeader: c.csrf, "Origin": "https://evil.example"}); r.status != 403 {
		t.Errorf("cross-origin post: %d", r.status)
	}
	c.htmx("POST", "/logout", nil)

	// Admin: everything, including changing the authentication settings.
	if r := c.login("admin-pass"); r.status != 303 {
		t.Fatalf("admin login: %d", r.status)
	}
	for _, path := range []string{"/settings", "/connections", "/hooks", "/tools", "/security", "/api/tool_files"} {
		if r := c.send("GET", path, nil, nil); r.status != 200 {
			t.Errorf("admin GET %s = %d", path, r.status)
		}
	}
}

func TestStaticLoginThrottle(t *testing.T) {
	c, _ := securedApp(t)
	for i := 0; i < 8; i++ {
		c.login("wrong")
	}
	if r := c.login("admin-pass"); r.status != 429 {
		t.Fatalf("not throttled: %d", r.status)
	}
}

func TestAPICredentials(t *testing.T) {
	c, _ := securedApp(t)
	basic := func(pw string) map[string]string {
		req := httptest.NewRequest("GET", "/", nil)
		req.SetBasicAuth("ci", pw)
		return map[string]string{"Authorization": req.Header.Get("Authorization"), "Content-Type": "application/json"}
	}
	submit := func(h map[string]string) int {
		req := httptest.NewRequest("POST", "/api/jobs", strings.NewReader(`{"tool":"echo","args":{"who":"x"}}`))
		for k, v := range h {
			req.Header.Set(k, v)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := c.app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode
	}
	if got := submit(nil); got != 401 {
		t.Errorf("no credentials: %d", got)
	}
	if got := submit(basic("wrong")); got != 401 {
		t.Errorf("wrong password: %d", got)
	}
	if got := submit(basic("viewer-pass")); got != 403 {
		t.Errorf("viewer password: %d", got)
	}
	if got := submit(basic("operator-pass")); got != 202 {
		t.Errorf("operator password: %d", got)
	}
	if got := submit(map[string]string{"Authorization": "Bearer abc"}); got != 401 {
		t.Errorf("bearer in static mode: %d", got)
	}

	// A tool password alone is enough for that tool, and nothing else.
	if err := setToolPassword("echo", "tool-pw-1"); err != nil {
		t.Fatal(err)
	}
	if got := submit(map[string]string{"X-Tool-Password": "tool-pw-1"}); got != 202 {
		t.Errorf("tool password: %d", got)
	}
	if got := submit(map[string]string{"X-Tool-Password": "bad"}); got != 401 {
		t.Errorf("wrong tool password: %d", got)
	}
	if got := submit(basic("operator-pass")); got != 202 {
		t.Errorf("operator on protected tool: %d", got)
	}
	jobs, _ := backend.Queue().List(10)
	seen := map[string]bool{}
	for _, j := range jobs {
		seen[j.SubmittedBy] = true
	}
	if !seen["tool-password"] || !seen["static:operator"] {
		t.Errorf("submitted_by values: %v", seen)
	}
	if got := c.send("GET", "/api/jobs", nil, map[string]string{"X-Tool-Password": "tool-pw-1"}); got.status != 401 {
		t.Errorf("tool password must not read the API: %d", got.status)
	}
}

func TestSecuritySettingsSave(t *testing.T) {
	c, svc := securedApp(t)
	c.login("admin-pass")
	// Duplicate passwords are refused.
	r := c.htmx("POST", "/security", url.Values{"mode": {"static"}, "operator_password": {"admin-pass"}})
	if r.status != 422 {
		t.Fatalf("duplicate password: %d %q", r.status, r.body)
	}
	// OIDC without the admin role mapping would lock everyone out.
	r = c.htmx("POST", "/security", url.Values{"mode": {"oidc"}, "oidc_issuer": {"https://idp.example"}, "oidc_client_id": {"x"},
		"oidc_auth_url": {"https://idp.example/a"}, "oidc_token_url": {"https://idp.example/t"}, "oidc_jwks_url": {"https://idp.example/j"}, "oidc_role_type": {"roles"}})
	if r.status != 422 || !strings.Contains(r.body, "ROLE_ADMIN") {
		t.Fatalf("oidc without admin role: %d %q", r.status, r.body)
	}
	// Change the operator password; other sessions end, ours stays.
	other := &client{t: t, app: c.app, cookies: map[string]string{}}
	other.login("operator-pass")
	r = c.htmx("POST", "/security", url.Values{"mode": {"static"}, "operator_password": {"new-operator"}})
	if r.status != 204 {
		t.Fatalf("save: %d %q", r.status, r.body)
	}
	if got := other.send("GET", "/", nil, nil); got.status != 302 {
		t.Errorf("other session survived: %d", got.status)
	}
	if got := c.send("GET", "/security", nil, nil); got.status != 200 || strings.Contains(got.body, "$2") {
		t.Errorf("own session / secrets: %d", got.status)
	}
	if cfg := svc.Config(); cfg.OperatorHash == "" || !strings.HasPrefix(cfg.OperatorHash, "$2") || cfg.AdminHash == "" {
		t.Errorf("hashes: %+v", cfg)
	}
	// Turning auth off from the UI works for an admin.
	if r := c.htmx("POST", "/security", url.Values{"mode": {"none"}}); r.status != 204 {
		t.Fatalf("turn off: %d", r.status)
	}
	if svc.Mode() != auth.ModeNone {
		t.Fatal("mode not none")
	}
}

func setToolPassword(name, pw string) error { return toolmanager.SetSubmitPassword(name, pw) }

func TestAPIErrorsAreJSON(t *testing.T) {
	app := newApp(t)
	for _, c := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/api/jobs", `{bad`, 400},
		{"POST", "/api/jobs", `{"tool":"nope"}`, 404},
		{"GET", "/api/jobs/zzzzzzz", ``, 404},
	} {
		req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != c.status || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") || !strings.Contains(string(b), `"error":"`) {
			t.Errorf("%s %s: %d %s %q", c.method, c.path, res.StatusCode, res.Header.Get("Content-Type"), b)
		}
	}
	// The HTML UI keeps the plain-text default.
	if r := do(t, app, "GET", "/jobs/zzzzzzz/nothing", nil, false); strings.HasPrefix(r.header.Get("Content-Type"), "application/json") {
		t.Errorf("UI error became JSON: %q", r.body)
	}
}
