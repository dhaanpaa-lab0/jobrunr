package web

import (
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"nexussds.com/jobrunr/app/auth"
	"nexussds.com/jobrunr/app/extedit"
	"nexussds.com/jobrunr/app/persistence"
)

// asLocalhost makes requests look like a direct connection from 127.0.0.1.
func asLocalhost(t *testing.T) {
	old := extedit.PeerIP
	extedit.PeerIP = func(*fiber.Ctx) net.IP { return net.ParseIP("127.0.0.1") }
	t.Cleanup(func() { extedit.PeerIP = old })
}

func doAs(t *testing.T, app *fiber.App, method, path, host, contentType, body string, headers map[string]string) resp {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = host
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, res.Header, string(b)}
}

func TestEditScriptButtonsOnlyOnDirectLocalhost(t *testing.T) {
	asLocalhost(t)
	app := newApp(t)
	for _, path := range []string{"/tools/new", "/tools/echo/edit", "/hooks"} {
		r := doAs(t, app, "GET", path, "localhost:8089", "", "", nil)
		if r.status != 200 || !strings.Contains(r.body, "Edit Script") || !strings.Contains(r.body, `id="ext-editor-config"`) {
			t.Fatalf("%s on localhost: status %d, buttons missing", path, r.status)
		}
		// proxied, remote host: no buttons and no editor config
		for _, h := range []struct {
			host    string
			headers map[string]string
		}{
			{"jobs.example.com", nil},
			{"localhost:8089", map[string]string{"X-Forwarded-For": "10.0.0.5"}},
			{"localhost:8089", map[string]string{"X-Real-IP": "10.0.0.5"}},
		} {
			r := doAs(t, app, "GET", path, h.host, "", "", h.headers)
			if r.status != 200 || strings.Contains(r.body, "Edit Script") || strings.Contains(r.body, "ext-editor-config") {
				t.Fatalf("%s via %v: status %d, buttons rendered", path, h, r.status)
			}
		}
	}
	// The tool editor has a button per script field and event script.
	r := doAs(t, app, "GET", "/tools/new", "localhost:8089", "", "", nil)
	if n := strings.Count(r.body, `data-ext-edit`); n != 9 { // script, js, sql, mongosh, file, 4 events
		t.Fatalf("tool editor has %d Edit Script buttons, want 9", n)
	}
	r = doAs(t, app, "GET", "/hooks", "localhost:8089", "", "", nil)
	if n := strings.Count(r.body, `data-ext-edit`); n != 4 {
		t.Fatalf("hooks page has %d Edit Script buttons, want 4", n)
	}
}

func TestSettingsExternalEditorsCard(t *testing.T) {
	asLocalhost(t)
	app := newApp(t)
	r := doAs(t, app, "GET", "/settings", "localhost:8089", "", "", nil)
	if r.status != 200 || !strings.Contains(r.body, "External Editors") {
		t.Fatalf("settings on localhost: %d", r.status)
	}
	for _, id := range []string{"nvim-qt", "nvim", "vim", "gvim", "code"} {
		if !strings.Contains(r.body, "<code>"+id+"</code>") {
			t.Errorf("seeded editor %s not listed", id)
		}
	}
	if strings.Contains(r.body, "$GLOBAL_nvim") || strings.Contains(r.body, `hx-delete="/settings/nvim`) {
		t.Fatal("editors appear as global settings")
	}
	r = doAs(t, app, "GET", "/settings", "jobs.example.com", "", "", nil)
	if r.status != 200 || strings.Contains(r.body, "External Editors") {
		t.Fatalf("settings remote: %d, card shown", r.status)
	}
}

func TestEditorsCRUDAndDefault(t *testing.T) {
	asLocalhost(t)
	app := newApp(t)
	form := "application/x-www-form-urlencoded"
	hx := map[string]string{"HX-Request": "true"}
	post := func(method, path string, v url.Values) resp {
		return doAs(t, app, method, path, "localhost:8089", form, v.Encode(), hx)
	}
	r := post("POST", "/editors", url.Values{"id": {"mine"}, "name": {"Mine"}, "command": {"my-ed"}, "args": {"--wait"}, "mode": {"graphical"}})
	if r.status != 200 || !strings.Contains(r.body, "<code>mine</code>") || !strings.Contains(r.body, "not found") {
		t.Fatalf("create: %d %s", r.status, r.body)
	}
	if r := post("POST", "/editors", url.Values{"id": {"mine"}, "name": {"Dup"}, "command": {"x"}}); r.status != 422 || r.header.Get("HX-Retarget") != "#flash" {
		t.Fatalf("duplicate: %d", r.status)
	}
	if r := post("POST", "/editors", url.Values{"id": {"bad one"}, "name": {"x"}, "command": {"x"}}); r.status != 422 {
		t.Fatalf("invalid id: %d", r.status)
	}
	if r := post("GET", "/editors/mine/edit", nil); r.status != 200 || !strings.Contains(r.body, `hx-put="/editors/mine"`) {
		t.Fatalf("edit row: %d", r.status)
	}
	if r := post("PUT", "/editors/mine", url.Values{"name": {"Renamed"}, "command": {"my-ed"}, "mode": {"terminal"}}); r.status != 200 || !strings.Contains(r.body, "Renamed") {
		t.Fatalf("update: %d", r.status)
	}
	if r := post("PUT", "/editor-settings", url.Values{"default": {"mine"}, "terminal": {"xterm -e {script}"}}); r.status != 200 || !strings.Contains(r.body, `value="mine" selected`) {
		t.Fatalf("default: %d %s", r.status, r.body)
	}
	if r := doAs(t, app, "GET", "/tools/new", "localhost:8089", "", "", nil); !strings.Contains(r.body, `"default":"mine"`) || !strings.Contains(r.body, "data-ext-caret") {
		t.Fatal("default editor not offered on the tool page")
	}
	if r := post("DELETE", "/editors/mine", nil); r.status != 200 || strings.Contains(r.body, "<code>mine</code>") || strings.Contains(r.body, `value="mine" selected`) {
		t.Fatalf("delete: %d", r.status)
	}
	if r := post("PUT", "/editor-settings", url.Values{"default": {"ghost"}}); r.status != 404 {
		t.Fatalf("unknown default: %d", r.status)
	}
	// Remote or proxied requests cannot manage editors.
	remote := doAs(t, app, "POST", "/editors", "jobs.example.com", form, url.Values{"id": {"x"}, "name": {"x"}, "command": {"x"}}.Encode(), hx)
	if remote.status != 403 {
		t.Fatalf("remote create: %d", remote.status)
	}
	if r := doAs(t, app, "GET", "/api/editors", "localhost:8089", "", "", map[string]string{"X-Forwarded-For": "1.2.3.4"}); r.status != 403 {
		t.Fatalf("proxied api list: %d", r.status)
	}
	r = doAs(t, app, "GET", "/api/editors", "localhost:8089", "", "", nil)
	var list struct {
		Editors []map[string]any `json:"editors"`
	}
	if r.status != 200 || json.Unmarshal([]byte(r.body), &list) != nil || len(list.Editors) != 5 {
		t.Fatalf("api list: %d %s", r.status, r.body)
	}
}

func TestLaunchEditorRoute(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub")
	}
	asLocalhost(t)
	app := newApp(t)
	stubDir := t.TempDir()
	stub := filepath.Join(stubDir, "stub")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nfor f; do :; done\necho stubbed >> \"$f\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	js := "application/json"
	if r := doAs(t, app, "PUT", "/api/editors/stub", "localhost:8089", js, `{"name":"Stub","command":"`+stub+`","mode":"graphical"}`, nil); r.status != 200 {
		t.Fatalf("add stub: %d %s", r.status, r.body)
	}
	launch := func(host, body string, headers map[string]string) resp {
		return doAs(t, app, "POST", "/tools/edit-external", host, js, body, headers)
	}
	r := launch("localhost:8089", `{"editor":"stub","kind":"inline","content":"select 1;\n","lang":"sql"}`, nil)
	var out struct{ Content string }
	if r.status != 200 || json.Unmarshal([]byte(r.body), &out) != nil || out.Content != "select 1;\nstubbed\n" {
		t.Fatalf("inline launch: %d %s", r.status, r.body)
	}
	// File editing stays inside ./tools.
	if r := launch("localhost:8089", `{"editor":"stub","kind":"file","file":"scripts/a.sh"}`, nil); r.status != 200 {
		t.Fatalf("file launch: %d %s", r.status, r.body)
	}
	if b, err := os.ReadFile(filepath.Join(persistence.SpecialFolders["tools"], "scripts", "a.sh")); err != nil || string(b) != "stubbed\n" {
		t.Fatalf("file = %q, %v", b, err)
	}
	for name, body := range map[string]string{
		"traversal": `{"editor":"stub","kind":"file","file":"../../etc/x"}`,
		"arbitrary": `{"editor":"/bin/sh","kind":"inline","content":"x"}`,
		"unknown":   `{"editor":"nope","kind":"inline"}`,
	} {
		if r := launch("localhost:8089", body, nil); r.status != 422 || !strings.Contains(r.body, `"error"`) {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	// Remote and proxied callers are refused before anything is started.
	if r := launch("jobs.example.com", `{"editor":"stub","kind":"inline"}`, nil); r.status != 403 {
		t.Fatalf("remote host: %d", r.status)
	}
	if r := launch("localhost:8089", `{"editor":"stub","kind":"inline"}`, map[string]string{"Forwarded": "for=1.2.3.4"}); r.status != 403 {
		t.Fatalf("proxied: %d", r.status)
	}
	if r := doAs(t, app, "POST", "/api/editors/launch", "jobs.example.com", js, `{"editor":"stub","kind":"inline"}`, nil); r.status != 403 {
		t.Fatalf("api remote: %d", r.status)
	}
}

func TestEditorRoutesNeedAdmin(t *testing.T) {
	asLocalhost(t)
	c, _ := securedApp(t)
	if r := c.login("operator-pass"); r.status != 303 {
		t.Fatalf("operator login: %d", r.status)
	}
	for _, rt := range []struct{ method, path string }{
		{"POST", "/tools/edit-external"}, {"POST", "/api/editors/launch"}, {"GET", "/api/editors"},
		{"PUT", "/api/editors/x"}, {"DELETE", "/api/editors/x"}, {"PUT", "/api/editor_settings"},
		{"POST", "/editors"}, {"PUT", "/editor-settings"}, {"DELETE", "/editors/vim"},
	} {
		if r := c.send(rt.method, rt.path, nil, map[string]string{auth.CSRFHeader: c.csrf, "Host": "localhost:8089"}); r.status != 403 {
			t.Errorf("operator %s %s = %d, want 403", rt.method, rt.path, r.status)
		}
	}
}
