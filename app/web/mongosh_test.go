package web

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"net/url"

	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/persistence"
	"nexussds.com/jobrunr/app/queue"
)

func saveConns(t *testing.T) {
	t.Helper()
	for _, c := range []queue.Connection{
		{Name: "mongo1", Driver: "mongodb", Host: "mdb", Database: "app", User: "me", Password: "topsecret"},
		{Name: "atlas", Driver: "mongodb", Host: "mongodb+srv://cluster0.abc.mongodb.net", Database: "app", User: "me", Password: "atlaspw"},
		{Name: "pg1", Driver: "postgres", Host: "h", Database: "d", User: "u"},
		{Name: "lite1", Driver: "sqlite", Database: "x.db"},
	} {
		if err := backend.Queue().SaveConnection(c, false); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMongoshToolEditor(t *testing.T) {
	app := newApp(t)
	saveConns(t)

	// The editor offers the mongosh type and only MongoDB connections for it.
	r := do(t, app, "GET", "/tools/new", nil, false)
	if !strings.Contains(r.body, `id="tf-mode-mongosh"`) || !strings.Contains(r.body, `id="tf-mongosh"`) {
		t.Fatal("mongosh type missing from the tool editor")
	}
	list := regexp.MustCompile(`(?s)<datalist id="tf-mongo-conn-list">(.*?)</datalist>`).FindStringSubmatch(r.body)
	if list == nil || !strings.Contains(list[1], `value="mongo1"`) || !strings.Contains(list[1], `value="atlas"`) ||
		strings.Contains(list[1], "pg1") || strings.Contains(list[1], "lite1") {
		t.Fatalf("mongosh connection suggestions: %v", list)
	}
	if strings.Contains(r.body, `<option value="mongosh"`) {
		t.Fatal("mongosh offered as an event script language")
	}

	form := url.Values{"name": {"mongo_tool"}, "title": {"Mongo"}, "mode": {"mongosh"}, "mongosh": {"print(process.env.who)\r\n"},
		"connection": {"{{.db}}"}, "sql": {"ignored"}, "script": {"ignored"},
		"param_name": {"db", "who"}, "param_label": {"DB", "Who"}, "param_type": {"connection", ""}, "param_driver": {"", ""}, "param_options": {"", ""}}
	if r := do(t, app, "POST", "/tools", form, true); r.status != 200 {
		t.Fatalf("create: %d %q", r.status, r.body)
	}
	edit := do(t, app, "GET", "/tools/mongo_tool/edit", nil, false)
	if edit.status != 200 || !strings.Contains(edit.body, "print(process.env.who)") || !strings.Contains(edit.body, `&#34;mode&#34;:&#34;mongosh&#34;`) {
		t.Fatalf("edit page: %d", edit.status)
	}
	if !strings.Contains(edit.body, "&#34;driver&#34;:&#34;mongodb&#34;") {
		t.Fatalf("connection parameter was not limited to mongodb: %s", edit.body)
	}
	if tl := do(t, app, "GET", "/tools", nil, false); !strings.Contains(tl.body, `badge bg-success me-1">mongosh`) {
		t.Fatal("mongosh badge missing from the tool list")
	}
	// The Run page offers only MongoDB connections.
	p := do(t, app, "GET", "/run/params?tool=mongo_tool", nil, true)
	if !strings.Contains(p.body, `<option value="mongo1">`) || !strings.Contains(p.body, `value="atlas"`) || strings.Contains(p.body, "pg1") || strings.Contains(p.body, "lite1") {
		t.Fatalf("run dropdown: %q", p.body)
	}

	// A stored non-MongoDB connection is refused when saving.
	bad := url.Values{"name": {"bad_tool"}, "title": {"Bad"}, "mode": {"mongosh"}, "mongosh": {"print(1)"}, "connection": {"pg1"}}
	if r := do(t, app, "POST", "/tools", bad, true); r.status != 422 || !strings.Contains(r.body, "can only use MongoDB connections") {
		t.Fatalf("pg connection saved: %d %q", r.status, r.body)
	}
	// ... and so is a non-MongoDB driver filter, through the form and the API.
	bad = url.Values{"name": {"bad_tool"}, "title": {"Bad"}, "mode": {"mongosh"}, "mongosh": {"print(1)"}, "connection": {"{{.d}}"},
		"param_name": {"d"}, "param_type": {"connection"}, "param_driver": {"postgres"}, "param_label": {"d"}, "param_options": {""}}
	if r := do(t, app, "POST", "/tools", bad, true); r.status != 422 {
		t.Fatalf("postgres param_driver saved: %d", r.status)
	}
	api := func(method, path, body string) resp {
		return doAs(t, app, method, path, "example.com", "application/json", body, nil)
	}
	if r := api("POST", "/api/tool_files", `{"name":"api_pg","title":"x","mongosh":"print(1)","connection":"pg1"}`); r.status != 400 {
		t.Fatalf("api pg: %d %s", r.status, r.body)
	}
	if r := api("POST", "/api/tool_files", `{"name":"api_mixed","title":"x","mongosh":"print(1)","connection":"mongo1","sql":"select 1"}`); r.status != 400 {
		t.Fatalf("api mixed: %d %s", r.status, r.body)
	}
	if r := api("POST", "/api/tool_files", `{"name":"api_hook","title":"x","mongosh":"print(1)","connection":"mongo1","before":{"lang":"mongosh","script":"print(1)"}}`); r.status != 400 {
		t.Fatalf("api hook lang: %d %s", r.status, r.body)
	}
	if r := api("PUT", "/api/global_hooks", `{"after":{"lang":"mongosh","script":"print(1)"}}`); r.status != 400 {
		t.Fatalf("api global hook: %d %s", r.status, r.body)
	}
	if r := api("POST", "/api/tool_files", `{"name":"api_ok","title":"x","mongosh":"print(1)","connection":"mongo1","tool_parameters":[]}`); r.status != 201 {
		t.Fatalf("api ok: %d %s", r.status, r.body)
	}
	if r := api("GET", "/api/tool_files/api_ok", ""); !strings.Contains(r.body, `"mongosh":"print(1)"`) {
		t.Fatalf("api get: %s", r.body)
	}
	if r := api("GET", "/api/selected_tool/api_ok", ""); !strings.Contains(r.body, `"mongosh":"print(1)"`) {
		t.Fatalf("selected tool: %s", r.body)
	}
	// Event script language lists in the UI stay bash and js.
	if r := do(t, app, "GET", "/hooks", nil, false); strings.Contains(r.body, ">mongosh<") {
		t.Fatal("hooks page offers mongosh")
	}
}

func TestMongoshToolRunsThroughQueue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub")
	}
	stub := filepath.Join(t.TempDir(), "mongosh")
	script := "#!/bin/sh\necho \"URI:$1\"\nwhile [ $# -gt 0 ]; do [ \"$1\" = \"--file\" ] && f=\"$2\"; shift; done\ncat \"$f\"\necho \"who=$who\"\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JOBRUNR_MONGOSH_BIN", stub)
	app := newApp(t)
	saveConns(t)
	// a script kept in an external file under ./tools
	if err := os.WriteFile(filepath.Join(persistence.SpecialFolders["tools"], "run.js"), []byte("print({{.who | jsonq}})\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"name": {"ext"}, "title": {"Ext"}, "mode": {"mongosh"}, "file": {"run.js"}, "connection": {"{{.db}}"},
		"param_name": {"db", "who"}, "param_label": {"", ""}, "param_type": {"connection", ""}, "param_driver": {"", ""}, "param_options": {"", ""}}
	if r := do(t, app, "POST", "/tools", form, true); r.status != 200 {
		t.Fatalf("create: %d %q", r.status, r.body)
	}
	r := do(t, app, "POST", "/run/queue", url.Values{"tool": {"ext"}, "arg.db": {"atlas"}, "arg.who": {`Ann "A"`}}, true)
	m := jobIDInBanner.FindStringSubmatch(r.body)
	if r.status != 200 || m == nil {
		t.Fatalf("queue: %d %q", r.status, r.body)
	}
	deadline := time.Now().Add(15 * time.Second)
	var job *queue.Job
	for {
		job, _ = backend.Queue().Get(m[1])
		if job != nil && job.Done() || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	lines, _, _ := backend.Queue().Lines(m[1], 0)
	out := strings.Join(lines, "\n")
	if job == nil || job.Status != queue.StatusComplete {
		t.Fatalf("job %+v\n%s", job, out)
	}
	for _, want := range []string{`URI:mongodb+srv://***@cluster0.abc.mongodb.net/app?authSource=admin`, `print("Ann \"A\"")`, `who=Ann "A"`} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	// The API never shows the connection or its password.
	api := doAs(t, app, "GET", "/api/jobs/"+m[1], "example.com", "", "", nil)
	if strings.Contains(api.body, "atlaspw") || strings.Contains(api.body, "MONGO_PASSWORD") || strings.Contains(out, "atlaspw") {
		t.Fatalf("password exposed: %s", api.body)
	}
	// Choosing a non-MongoDB connection at run time is refused before mongosh starts.
	r = do(t, app, "POST", "/run/queue", url.Values{"tool": {"ext"}, "arg.db": {"pg1"}, "arg.who": {"x"}}, true)
	if r.status == 200 && jobIDInBanner.MatchString(r.body) || !strings.Contains(r.body, "can only use MongoDB connections") {
		t.Fatalf("pg connection accepted at run time: %d %q", r.status, r.body)
	}
}
