package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"nexussds.com/jobrunr/app/auth"
	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/persistence"
	"nexussds.com/jobrunr/app/queue"
)

const echoTool = `title: "Echo"
script: |
  echo "row | one"
  echo "  indented" >&2
  echo "who=$who"
tool_parameters:
  - param_name: "who"
    param_label: "Who"
    param_options: {}
`

// Importing persistence creates ./data, ./log, ./tmp, ./tools and tools.txt in
// the package directory; remove the empty leftovers after the tests.
func TestMain(m *testing.M) {
	code := m.Run()
	for _, d := range []string{"data", "log", "tmp", "tools", "output"} {
		_ = os.Remove(d)
	}
	_ = os.Remove("tools.txt")
	os.Exit(code)
}

// newApp builds the full app (JSON API + HTML UI) on temp data and tools dirs.
func newApp(t *testing.T) *fiber.App {
	app, _ := newAppAuth(t, false)
	return app
}

// newAppAuth is newApp, optionally with the authentication middleware and routes.
func newAppAuth(t *testing.T, secured bool) (*fiber.App, *auth.Service) {
	t.Helper()
	data, tools, output := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "echo.tool.yaml"), []byte(echoTool), 0o644); err != nil {
		t.Fatal(err)
	}
	oldData, oldTools, oldOutput := persistence.SpecialFolders["data"], persistence.SpecialFolders["tools"], persistence.SpecialFolders["output"]
	persistence.SpecialFolders["data"], persistence.SpecialFolders["tools"], persistence.SpecialFolders["output"] = data, tools, output
	t.Cleanup(func() {
		persistence.SpecialFolders["data"], persistence.SpecialFolders["tools"], persistence.SpecialFolders["output"] = oldData, oldTools, oldOutput
	})
	t.Setenv("JOBRUNR_BRAND", "Test Brand")

	app := fiber.New(fiber.Config{ErrorHandler: backend.ErrorHandler})
	var svc *auth.Service
	if secured {
		svc = auth.NewService(backend.Queue)
		app.Use(svc.Middleware())
	}
	backend.SetupRoutes(app)
	if secured {
		RegisterAuth(app, svc)
	}
	Register(app)
	t.Cleanup(func() { backend.Queue().Close() })
	return app, svc
}

type resp struct {
	status int
	header http.Header
	body   string
}

// do sends a request; htmx adds the HX-Request header the way htmx does.
func do(t *testing.T, app *fiber.App, method, path string, form url.Values, htmx bool) resp {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, res.Header, string(b)}
}

func TestPagesRenderWithBrandAndActiveNav(t *testing.T) {
	app := newApp(t)
	for path, active := range map[string]string{"/": "History", "/run": "Runner", "/settings": "Settings", "/tools": "Tool Files"} {
		r := do(t, app, "GET", path, nil, false)
		if r.status != 200 || !strings.Contains(r.body, "<!doctype html>") && !strings.Contains(r.body, "<!DOCTYPE html>") {
			t.Fatalf("%s: status %d", path, r.status)
		}
		if !strings.Contains(r.body, "Test Brand") {
			t.Fatalf("%s: brand missing", path)
		}
		if !strings.Contains(r.body, `nav-link active" href="`+path+`">`+active) {
			t.Fatalf("%s: %q not marked active", path, active)
		}
	}
	if r := do(t, app, "GET", "/static/htmx.min.js", nil, false); r.status != 200 || !strings.Contains(r.body, "htmx") {
		t.Fatalf("static asset: %d", r.status)
	}
}

func TestErrorsAreRetargetedOnlyForHTMX(t *testing.T) {
	app := newApp(t)
	form := url.Values{"key": {"bad key"}, "value": {"x"}}
	r := do(t, app, "POST", "/settings", form, true)
	if r.status != 422 || r.header.Get("HX-Retarget") != "#flash" || !strings.Contains(r.body, "alert-danger") {
		t.Fatalf("htmx: %d %v %q", r.status, r.header, r.body)
	}
	r = do(t, app, "POST", "/settings", form, false)
	if r.status != 422 || r.header.Get("HX-Retarget") != "" || strings.Contains(r.body, "<div") {
		t.Fatalf("plain: %d %v %q", r.status, r.header, r.body)
	}
}

func TestSettingsCRUD(t *testing.T) {
	app := newApp(t)
	r := do(t, app, "POST", "/settings", url.Values{"key": {"site.name"}, "value": {"<HQ>"}}, true)
	if r.status != 200 || !strings.Contains(r.body, "site.name") || !strings.Contains(r.body, "&lt;HQ&gt;") {
		t.Fatalf("create: %d %q", r.status, r.body)
	}
	if r := do(t, app, "GET", "/settings/site.name/edit", nil, true); !strings.Contains(r.body, `hx-put="/settings/site.name"`) {
		t.Fatalf("edit row: %q", r.body)
	}
	if r := do(t, app, "PUT", "/settings/site.name", url.Values{"value": {"Updated"}}, true); !strings.Contains(r.body, "Updated") {
		t.Fatalf("update: %q", r.body)
	}
	if r := do(t, app, "GET", "/settings", nil, false); !strings.Contains(r.body, "Updated") {
		t.Fatal("setting not on page")
	}
	if r := do(t, app, "DELETE", "/settings/site.name", nil, true); r.status != 200 || r.body != "" {
		t.Fatalf("delete: %d %q", r.status, r.body)
	}
	if r := do(t, app, "GET", "/settings/site.name", nil, true); r.status != 404 {
		t.Fatalf("deleted setting should 404, got %d", r.status)
	}
}

func TestToolFilesCreateEditDelete(t *testing.T) {
	app := newApp(t)
	form := url.Values{
		"name": {"mine"}, "title": {"Mine"}, "mode": {"script"}, "script": {"echo $x\n"}, "shell": {"sh"},
		"timeout": {"10s"}, "command": {"ignored"},
		"param_name": {"x"}, "param_label": {"X"}, "param_options": {"a=Alpha\nb=Beta"},
	}
	r := do(t, app, "POST", "/tools", form, true)
	if r.status != 200 || !strings.HasPrefix(r.header.Get("HX-Redirect"), "/tools?notice=") {
		t.Fatalf("create: %d %v %q", r.status, r.header, r.body)
	}
	if r := do(t, app, "POST", "/tools", form, true); r.status != 409 {
		t.Fatalf("duplicate should be 409, got %d", r.status)
	}
	edit := do(t, app, "GET", "/tools/mine/edit", nil, false)
	if edit.status != 200 || !strings.Contains(edit.body, "script") || !strings.Contains(edit.body, "a=Alpha") {
		t.Fatalf("edit page: %d", edit.status)
	}
	// the runner offers the new tool with its dropdown options
	if r := do(t, app, "GET", "/run/params?tool=mine", nil, true); !strings.Contains(r.body, "<option value=\"a\">Alpha") {
		t.Fatalf("params: %q", r.body)
	}
	// both command and script / neither are rejected with a readable message
	bad := url.Values{"name": {"bad"}, "title": {"x"}, "mode": {"command"}, "command": {""}}
	if r := do(t, app, "POST", "/tools", bad, true); r.status != 422 || !strings.Contains(r.body, "command or a script is required") {
		t.Fatalf("validation: %d %q", r.status, r.body)
	}
	if r := do(t, app, "PUT", "/tools/missing", form, true); r.status != 404 {
		t.Fatalf("update missing: %d", r.status)
	}
	if r := do(t, app, "DELETE", "/tools/mine", nil, true); r.status != 200 {
		t.Fatalf("delete: %d", r.status)
	}
	if r := do(t, app, "GET", "/tools/mine/edit", nil, false); r.status != 404 {
		t.Fatalf("deleted tool edit page: %d", r.status)
	}
}

var jobIDInBanner = regexp.MustCompile(`<strong class="user-select-all">([0-9a-z]{7})</strong>`)

func TestQueueRunStreamAndReplay(t *testing.T) {
	app := newApp(t)
	if r := do(t, app, "POST", "/run/queue", url.Values{}, true); r.status != 422 {
		t.Fatalf("no tool: %d", r.status)
	}
	r := do(t, app, "POST", "/run/queue", url.Values{"tool": {"echo"}, "arg.who": {"bob"}}, true)
	m := jobIDInBanner.FindStringSubmatch(r.body)
	if r.status != 200 || m == nil {
		t.Fatalf("queue: %d %q", r.status, r.body)
	}
	id := m[1]

	// SSE: ordered events, stdout and stderr interleaved, ends with done.
	// '|' and leading spaces must survive (psql-style output).
	check := func(label string) {
		t.Helper()
		s := do(t, app, "GET", "/jobs/"+id+"/stream", nil, false)
		if s.status != 200 || !strings.HasPrefix(s.header.Get("Content-Type"), "text/event-stream") {
			t.Fatalf("%s: %d %v", label, s.status, s.header)
		}
		var lines []string
		for l := range strings.SplitSeq(s.body, "\n") {
			if rest, ok := strings.CutPrefix(l, `data: <div class="out-line">`); ok {
				lines = append(lines, strings.TrimSuffix(rest, "</div>"))
			}
		}
		want := []string{"row | one", "  indented", "who=bob"}
		if strings.Join(lines, "\n") != strings.Join(want, "\n") {
			t.Fatalf("%s: lines %q\n%s", label, lines, s.body)
		}
		if !strings.Contains(s.body, "bg-success\">complete") || !strings.HasSuffix(strings.TrimSpace(s.body), "data: done") {
			t.Fatalf("%s: missing final status/done:\n%s", label, s.body)
		}
	}
	check("live-or-replay")
	check("replay")

	// the job page connects to that stream and the history lists the job
	if p := do(t, app, "GET", "/jobs/"+id, nil, false); p.status != 200 || !strings.Contains(p.body, `sse-connect="/jobs/`+id+`/stream"`) {
		t.Fatalf("job page: %d", p.status)
	}
	if h := do(t, app, "GET", "/history/rows?q=ECHO", nil, true); !strings.Contains(h.body, id) {
		t.Fatalf("history filter: %q", h.body)
	}
	if h := do(t, app, "GET", "/history/rows?q=zzzz", nil, true); !strings.Contains(h.body, "No jobs found") {
		t.Fatalf("history empty: %q", h.body)
	}
	// navbar lookup normalises the id
	if l := do(t, app, "GET", "/jobs?id=+"+strings.ToUpper(id), nil, false); l.status != 302 || !strings.HasSuffix(l.header.Get("Location"), "/jobs/"+id) {
		t.Fatalf("lookup: %d %v", l.status, l.header)
	}
}

func TestUnknownJob(t *testing.T) {
	app := newApp(t)
	if r := do(t, app, "GET", "/jobs/nope123", nil, false); r.status != 404 || !strings.Contains(r.body, "Job not found") {
		t.Fatalf("page: %d", r.status)
	}
	s := do(t, app, "GET", "/jobs/nope123/stream", nil, false)
	if !strings.Contains(s.body, "not found") || !strings.HasSuffix(strings.TrimSpace(s.body), "data: done") {
		t.Fatalf("stream: %q", s.body)
	}
}

func TestImmediateRunIsOneShot(t *testing.T) {
	app := newApp(t)
	r := do(t, app, "POST", "/run/immediate", url.Values{"tool": {"echo"}, "arg.who": {"amy"}}, true)
	m := regexp.MustCompile(`sse-connect="(/run/stream/[0-9a-f]+)"`).FindStringSubmatch(r.body)
	if r.status != 200 || m == nil {
		t.Fatalf("immediate: %d %q", r.status, r.body)
	}
	s := do(t, app, "GET", m[1], nil, false)
	for _, want := range []string{"row | one", "  indented", "who=amy", "bg-success\">complete", "data: done"} {
		if !strings.Contains(s.body, want) {
			t.Fatalf("missing %q in:\n%s", want, s.body)
		}
	}
	if again := do(t, app, "GET", m[1], nil, false); !strings.Contains(again.body, "expired") {
		t.Fatalf("token reuse: %q", again.body)
	}
	if bad := do(t, app, "POST", "/run/immediate", url.Values{"tool": {"nope"}}, true); bad.status != 404 {
		t.Fatalf("unknown tool: %d", bad.status)
	}
}

func TestImmediateFailureShowsFailedStatus(t *testing.T) {
	app := newApp(t)
	tools := persistence.SpecialFolders["tools"]
	os.WriteFile(filepath.Join(tools, "boom.tool.yaml"), []byte("title: Boom\nscript: |\n  echo oops >&2\n  exit 3\n"), 0o644)
	r := do(t, app, "POST", "/run/immediate", url.Values{"tool": {"boom"}}, true)
	m := regexp.MustCompile(`sse-connect="(/run/stream/[0-9a-f]+)"`).FindStringSubmatch(r.body)
	s := do(t, app, "GET", m[1], nil, false)
	if !strings.Contains(s.body, "oops") || !strings.Contains(s.body, "bg-danger\">failed") {
		t.Fatalf("stream:\n%s", s.body)
	}
}

func TestDisableImmediatePerTool(t *testing.T) {
	app := newApp(t)
	form := url.Values{"name": {"queued-only"}, "title": {"Queued Only"}, "mode": {"command"}, "command": {"echo hi"}, "disable_immediate": {"1"}}
	if r := do(t, app, "POST", "/tools", form, true); r.status != 200 && r.status != 204 {
		t.Fatalf("create: %d %q", r.status, r.body)
	}
	if edit := do(t, app, "GET", "/tools/queued-only/edit", nil, false); !strings.Contains(edit.body, `name="disable_immediate"`) || !regexp.MustCompile(`name="disable_immediate"[^>]*checked`).MatchString(edit.body) {
		t.Fatalf("checkbox not checked on edit page")
	}
	for path, want := range map[string]string{
		"/run/params?tool=queued-only": `{"immediate-state":{"disabled":true}}`,
		"/run/params?tool=echo":        `{"immediate-state":{"disabled":false}}`,
		"/run/params?tool=":            `{"immediate-state":{"disabled":false}}`,
	} {
		if r := do(t, app, "GET", path, nil, true); r.header.Get("HX-Trigger") != want {
			t.Fatalf("%s: HX-Trigger = %q, want %q", path, r.header.Get("HX-Trigger"), want)
		}
	}
	if r := do(t, app, "POST", "/run/immediate", url.Values{"tool": {"queued-only"}}, true); r.status != 403 {
		t.Fatalf("immediate run must be refused: %d %q", r.status, r.body)
	}
	if r := do(t, app, "POST", "/run/queue", url.Values{"tool": {"queued-only"}}, true); r.status != 200 {
		t.Fatalf("queueing still works: %d %q", r.status, r.body)
	}
}

func TestConnectionParameterDropdown(t *testing.T) {
	app := newApp(t)
	for _, c := range []queue.Connection{
		{Name: "pg1", Driver: "postgres", Host: "h", Database: "d", User: "u"},
		{Name: "maria1", Driver: "mariadb", Host: "h", Database: "d", User: "u"},
	} {
		if err := backend.Queue().SaveConnection(c, false); err != nil {
			t.Fatal(err)
		}
	}
	form := url.Values{"name": {"pick"}, "title": {"Pick"}, "mode": {"sql"}, "sql": {"select 1"}, "connection": {"{{.db}}"},
		"param_name": {"db"}, "param_label": {"Connection"}, "param_options": {"ignored=x"}, "param_type": {"connection"}, "param_driver": {"mariadb"}}
	if r := do(t, app, "POST", "/tools", form, true); r.status != 200 && r.status != 204 {
		t.Fatalf("create: %d %q", r.status, r.body)
	}
	r := do(t, app, "GET", "/run/params?tool=pick", nil, true)
	if !strings.Contains(r.body, `<option value="maria1">`) || strings.Contains(r.body, "pg1") || strings.Contains(r.body, "ignored") {
		t.Fatalf("expected a mariadb-only dropdown: %q", r.body)
	}
	if edit := do(t, app, "GET", "/tools/pick/edit", nil, false); !strings.Contains(edit.body, "connection") || !strings.Contains(edit.body, "mariadb") {
		t.Fatalf("edit page lost the parameter type")
	}
}

func TestToolSubmissionPassword(t *testing.T) {
	app := newApp(t)
	// Set via the editor on an existing tool (title/command resent as the form does).
	edit := url.Values{"title": {"Echo"}, "mode": {"command"}, "command": {"echo hi"}, "submit_password": {"tool-pw-1"}}
	if r := do(t, app, "PUT", "/tools/echo", edit, true); r.status != 200 {
		t.Fatalf("set password: %d %q", r.status, r.body)
	}
	raw, _ := os.ReadFile(filepath.Join(persistence.SpecialFolders["tools"], "echo.tool.yaml"))
	if !strings.Contains(string(raw), "submit_password_hash: $2") || strings.Contains(string(raw), "tool-pw-1") {
		t.Fatalf("hash not stored properly:\n%s", raw)
	}
	if p := do(t, app, "GET", "/tools/echo/edit", nil, false); !strings.Contains(p.body, "leave blank to keep") || strings.Contains(p.body, "$2") {
		t.Fatalf("editor page: %q", p.body)
	}

	// Enforced for queue, immediate and API; the Run form asks for it.
	run := func(path string, pw string) int {
		f := url.Values{"tool": {"echo"}, "arg.who": {"x"}}
		if pw != "" {
			f.Set("tool_password", pw)
		}
		return do(t, app, "POST", path, f, true).status
	}
	for _, path := range []string{"/run/queue", "/run/immediate"} {
		if c := run(path, ""); c != 401 {
			t.Errorf("%s without password: %d", path, c)
		}
		if c := run(path, "wrong"); c != 401 {
			t.Errorf("%s wrong password: %d", path, c)
		}
		if c := run(path, "tool-pw-1"); c != 200 {
			t.Errorf("%s right password: %d", path, c)
		}
	}
	if p := do(t, app, "GET", "/run/params?tool=echo", nil, true); !strings.Contains(p.body, `name="tool_password"`) {
		t.Fatalf("run form lacks password field: %q", p.body)
	}
	req := httptest.NewRequest("POST", "/api/jobs", strings.NewReader(`{"tool":"echo","args":{"who":"x"}}`))
	req.Header.Set("Content-Type", "application/json")
	if res, _ := app.Test(req, -1); res.StatusCode != 401 {
		t.Fatalf("api without password: %d", res.StatusCode)
	}
	req = httptest.NewRequest("POST", "/api/jobs", strings.NewReader(`{"tool":"echo","args":{"who":"x"}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Tool-Password", "tool-pw-1")
	if res, _ := app.Test(req, -1); res.StatusCode != 202 {
		t.Fatalf("api with header password: %d", res.StatusCode)
	}

	// A plain edit keeps the password; the checkbox removes it.
	edit.Del("submit_password")
	do(t, app, "PUT", "/tools/echo", edit, true)
	if c := run("/run/queue", ""); c != 401 {
		t.Fatalf("password lost on edit: %d", c)
	}
	edit.Set("clear_submit_password", "1")
	do(t, app, "PUT", "/tools/echo", edit, true)
	if c := run("/run/queue", ""); c != 200 {
		t.Fatalf("password not removed: %d", c)
	}
	// Too short is rejected.
	edit.Set("submit_password", "abc")
	if r := do(t, app, "PUT", "/tools/echo", edit, true); r.status != 422 {
		t.Fatalf("short password: %d", r.status)
	}
}

const csvTool = `title: "CSV tool"
connection: "duck"
csv: true
sql: |-
  SELECT i AS id, 'row ' || i AS label FROM range(3) t(i);
tool_parameters: []
`

func TestSQLToolCSVDownloadAndAPI(t *testing.T) {
	app := newApp(t)
	if err := os.WriteFile(filepath.Join(persistence.SpecialFolders["tools"], "csvtool.tool.yaml"), []byte(csvTool), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := backend.Queue().SaveConnection(queue.Connection{Name: "duck", Driver: "duckdb", Database: ":memory:"}, false); err != nil {
		t.Fatal(err)
	}
	// A tool without csv (echo) must not offer one.
	plain := do(t, app, "POST", "/run/queue", url.Values{"tool": {"echo"}, "arg.who": {"x"}}, true)
	plainID := jobIDInBanner.FindStringSubmatch(plain.body)[1]

	r := do(t, app, "POST", "/run/queue", url.Values{"tool": {"csvtool"}}, true)
	m := jobIDInBanner.FindStringSubmatch(r.body)
	if r.status != 200 || m == nil {
		t.Fatalf("queue: %d %q", r.status, r.body)
	}
	id := m[1]

	// The SSE replay ends with a download link once the job is done.
	var stream resp
	for range 100 {
		stream = do(t, app, "GET", "/jobs/"+id+"/stream", nil, false)
		if strings.Contains(stream.body, "event: csv") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(stream.body, `href=\"/csv/`+id+`.csv`) && !strings.Contains(stream.body, `href="/csv/`+id+`.csv"`) {
		t.Fatalf("no csv link in stream:\n%s", stream.body)
	}

	want := "id,label\n0,row 0\n1,row 1\n2,row 2\n"
	for _, path := range []string{"/csv/" + id + ".csv", "/api/jobs/" + id + "/csv"} {
		d := do(t, app, "GET", path, nil, false)
		if d.status != 200 || d.body != want || !strings.HasPrefix(d.header.Get("Content-Type"), "text/csv") ||
			!strings.Contains(d.header.Get("Content-Disposition"), id+".csv") {
			t.Fatalf("%s: %d %v %q", path, d.status, d.header, d.body)
		}
	}
	if _, err := os.Stat(filepath.Join(persistence.SpecialFolders["output"], id+".csv")); err != nil {
		t.Fatalf("file not in the output folder: %v", err)
	}
	if j := do(t, app, "GET", "/api/jobs/"+id, nil, false); !strings.Contains(j.body, `"csv_files":["`+id+`.csv"]`) {
		t.Fatalf("job json: %s", j.body)
	}

	for path, code := range map[string]int{
		"/api/jobs/" + id + "/csv?result=2": 404,
		"/api/jobs/" + plainID + "/csv":     404,
		"/api/jobs/nosuchjob/csv":           404,
		"/csv/..%2Fjobrunr.db":              404,
		"/csv/nothere.csv":                  404,
		"/csv/" + id + ".txt":               404,
	} {
		if d := do(t, app, "GET", path, nil, false); d.status != code {
			t.Errorf("%s: got %d want %d", path, d.status, code)
		}
	}

	// Execute Immediate saves a file and links it too.
	im := do(t, app, "POST", "/run/immediate", url.Values{"tool": {"csvtool"}}, true)
	tok := regexp.MustCompile(`/run/stream/([0-9a-f]+)`).FindStringSubmatch(im.body)
	if tok == nil {
		t.Fatalf("immediate: %d %q", im.status, im.body)
	}
	st := do(t, app, "GET", "/run/stream/"+tok[1], nil, false)
	link := regexp.MustCompile(`/csv/(immediate-[0-9a-f]+\.csv)`).FindStringSubmatch(st.body)
	if link == nil {
		t.Fatalf("immediate stream has no csv link:\n%s", st.body)
	}
	if d := do(t, app, "GET", "/csv/"+link[1], nil, false); d.status != 200 || d.body != want {
		t.Fatalf("immediate csv: %d %q", d.status, d.body)
	}
}

func TestOutputFileManager(t *testing.T) {
	app := newApp(t)
	out := persistence.SpecialFolders["output"]
	if p := do(t, app, "GET", "/files", nil, false); p.status != 200 || !strings.Contains(p.body, "output folder is empty") {
		t.Fatalf("empty page: %d %q", p.status, p.body)
	}
	os.WriteFile(filepath.Join(out, "abc1234.csv"), []byte("a,b\n1,2\n"), 0o644)
	os.WriteFile(filepath.Join(out, "notes.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(out, "busy.csv.part"), []byte("x"), 0o644) // in progress: hidden
	os.WriteFile(filepath.Join(out, ".hidden"), []byte("x"), 0o644)
	os.Mkdir(filepath.Join(out, "subdir"), 0o755)
	secret := filepath.Join(t.TempDir(), "secret.txt")
	os.WriteFile(secret, []byte("top secret"), 0o644)
	os.Symlink(secret, filepath.Join(out, "link.txt")) // must not be followed

	p := do(t, app, "GET", "/files", nil, false)
	for _, want := range []string{"abc1234.csv", "notes.txt", "2 files", "/files/abc1234.csv/download"} {
		if !strings.Contains(p.body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, hidden := range []string{"busy.csv.part", ".hidden", "subdir", "link.txt"} {
		if strings.Contains(p.body, ">"+hidden+"<") {
			t.Errorf("page should not list %q", hidden)
		}
	}
	if !strings.Contains(p.body, `href="/files"`) {
		t.Error("nav link missing")
	}

	d := do(t, app, "GET", "/files/abc1234.csv/download", nil, false)
	if d.status != 200 || d.body != "a,b\n1,2\n" || !strings.HasPrefix(d.header.Get("Content-Type"), "text/csv") ||
		!strings.Contains(d.header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("csv download: %d %v %q", d.status, d.header, d.body)
	}
	if d := do(t, app, "GET", "/files/notes.txt/download", nil, false); d.status != 200 || d.body != "hello" || !strings.Contains(d.header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("txt download: %d %v", d.status, d.header)
	}
	for _, path := range []string{"/files/..%2Fdata/download", "/files/link.txt/download", "/files/subdir/download",
		"/files/busy.csv.part/download", "/files/.hidden/download", "/files/missing.csv/download"} {
		if d := do(t, app, "GET", path, nil, false); d.status != 404 {
			t.Errorf("%s: %d", path, d.status)
		}
	}
	if r := do(t, app, "DELETE", "/files/link.txt", nil, true); r.status != 404 {
		t.Errorf("delete symlink: %d", r.status)
	}
	if r := do(t, app, "DELETE", "/files/..%2F..%2Fx", nil, true); r.status != 404 {
		t.Errorf("delete traversal: %d", r.status)
	}
	if b, _ := os.ReadFile(secret); string(b) != "top secret" {
		t.Fatal("file outside the folder was touched")
	}

	if r := do(t, app, "DELETE", "/files/abc1234.csv", nil, true); r.status != 200 {
		t.Fatalf("delete: %d %q", r.status, r.body)
	}
	if _, err := os.Stat(filepath.Join(out, "abc1234.csv")); !os.IsNotExist(err) {
		t.Fatal("file still exists")
	}
	if r := do(t, app, "DELETE", "/files/abc1234.csv", nil, true); r.status != 404 {
		t.Errorf("second delete: %d", r.status)
	}
}

func TestToolScriptFileFromEditor(t *testing.T) {
	app := newApp(t)
	dir := persistence.SpecialFolders["tools"]
	os.WriteFile(filepath.Join(dir, "ext.js"), []byte("console.log('from file')\n"), 0o644)
	form := url.Values{"name": {"extjs"}, "title": {"Ext"}, "mode": {"js"}, "js": {"console.log('ignored')"}, "file": {"ext.js"}}
	if r := do(t, app, "POST", "/tools", form, true); r.status != 200 && r.status != 204 {
		t.Fatalf("create: %d %q", r.status, r.body)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "extjs.tool.yaml"))
	if !strings.Contains(string(raw), "js_file: ext.js") || strings.Contains(string(raw), "ignored") || strings.Contains(string(raw), "from file") {
		t.Fatalf("yaml:\n%s", raw)
	}
	edit := do(t, app, "GET", "/tools/extjs/edit", nil, false)
	if !strings.Contains(edit.body, `value="ext.js"`) || strings.Contains(edit.body, "from file") {
		t.Fatalf("editor should show only the file reference")
	}
	bad := url.Values{"name": {"extbad"}, "title": {"Bad"}, "mode": {"js"}, "file": {"../x.js"}}
	if r := do(t, app, "POST", "/tools", bad, true); r.status == 200 || r.status == 204 {
		t.Fatalf("path escape accepted: %d", r.status)
	}
}

func TestLuaToolRejected(t *testing.T) {
	app := newApp(t)
	form := url.Values{"name": {"oldlua"}, "title": {"Old"}, "mode": {"lua"}, "lua": {"print(1)"}}
	r := do(t, app, "POST", "/tools", form, true)
	if r.status < 400 || r.status >= 500 {
		t.Fatalf("lua tool accepted: %d %q", r.status, r.body)
	}
	if _, err := os.Stat(filepath.Join(persistence.SpecialFolders["tools"], "oldlua.tool.yaml")); err == nil {
		t.Fatal("a Lua tool was saved")
	}
}

func TestGlobalHooksEditorAndRun(t *testing.T) {
	app := newApp(t)
	if r := do(t, app, "GET", "/hooks", nil, false); r.status != 200 || !strings.Contains(r.body, `nav-link active" href="/hooks">Global Hooks`) || !strings.Contains(r.body, "Global before script") {
		t.Fatalf("page: %d", r.status)
	}
	// A bad script is refused with an alert in the flash area, and nothing is saved.
	bad := do(t, app, "PUT", "/hooks", url.Values{"before_lang": {"js"}, "before_script": {"function ("}}, true)
	if bad.status != 422 || bad.header.Get("HX-Retarget") != "#flash" || !strings.Contains(bad.body, "JavaScript syntax error") {
		t.Fatalf("bad: %d %v %q", bad.status, bad.header, bad.body)
	}
	ok := do(t, app, "PUT", "/hooks", url.Values{
		"before_lang": {"bash"}, "before_script": {"echo start $tool_name"},
		"after_lang": {"js"}, "after_script": {"console.log('end', job_status)"},
	}, true)
	if ok.status != 200 || !strings.HasPrefix(ok.header.Get("HX-Redirect"), "/hooks?notice=") {
		t.Fatalf("save: %d %v", ok.status, ok.header)
	}
	page := do(t, app, "GET", "/hooks?notice=Saved", nil, false)
	if !strings.Contains(page.body, "echo start $tool_name") || !strings.Contains(page.body, "Saved") {
		t.Fatalf("saved page: %q", page.body)
	}

	r := do(t, app, "POST", "/run/queue", url.Values{"tool": {"echo"}, "arg.who": {"bob"}}, true)
	m := jobIDInBanner.FindStringSubmatch(r.body)
	if m == nil {
		t.Fatalf("queue: %d %q", r.status, r.body)
	}
	s := do(t, app, "GET", "/jobs/"+m[1]+"/stream", nil, false)
	for _, want := range []string{"[global before] start ECHO", "who=bob", "[global after] end complete"} {
		if !strings.Contains(s.body, want) {
			t.Errorf("output missing %q:\n%s", want, s.body)
		}
	}

	// Clearing both scripts removes them.
	if c := do(t, app, "PUT", "/hooks", url.Values{"before_lang": {"bash"}, "after_lang": {"js"}}, true); c.status != 200 {
		t.Fatalf("clear: %d", c.status)
	}
	if p := do(t, app, "GET", "/hooks", nil, false); strings.Contains(p.body, "echo start") {
		t.Fatal("cleared script still shown")
	}
}
