package toolmanager

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nexussds.com/jobrunr/app/queue"
	"nexussds.com/jobrunr/app/sqlrun"
)

func mongoResolver(name string) ([]string, error) {
	switch name {
	case "mongo":
		return sqlrun.Conn{Driver: sqlrun.DriverMongoDB, Host: "mdb", Database: "app", User: "me", Password: "s3cret"}.Env(), nil
	case "pg":
		return sqlrun.Conn{Driver: sqlrun.DriverPostgres, Host: "pg", Database: "d", User: "u"}.Env(), nil
	case "maria":
		return sqlrun.Conn{Driver: sqlrun.DriverMariaDB, Host: "m", Database: "d", User: "u"}.Env(), nil
	case "lite":
		return sqlrun.Conn{Driver: sqlrun.DriverSQLite, Database: "x.db"}.Env(), nil
	case "duck":
		return sqlrun.Conn{Driver: sqlrun.DriverDuckDB, Database: "x.db"}.Env(), nil
	}
	return nil, queue.ErrConnNotFound
}

func TestRenderMongosh(t *testing.T) {
	t.Setenv("MONGOSH_TEST_DEFAULT", "from-env")
	tool := &Tool{
		Title:      "m",
		Mongosh:    `db.c.find({ name: {{.name | jsonq}}, tag: process.env.tag, k: process.env.GLOBAL_API_KEY })`,
		Connection: "{{.db}}",
		Timeout:    "30s",
		ToolParameters: []ToolParameter{
			{ParamName: "tag", ParamEnv: "MONGOSH_TEST_DEFAULT"},
		},
	}
	r, err := tool.RenderMongosh(map[string]any{"name": `O"Brien`, "db": "mongo"}, map[string]string{"API-KEY": "k1"}, mongoResolver)
	if err != nil {
		t.Fatal(err)
	}
	if want := `db.c.find({ name: "O\"Brien", tag: process.env.tag, k: process.env.GLOBAL_API_KEY })`; r.Command != want {
		t.Fatalf("command = %q", r.Command)
	}
	if r.Shell != queue.ShellMongosh || r.Timeout.Seconds() != 30 {
		t.Fatalf("got %+v", r)
	}
	has := func(e string) bool {
		for _, v := range r.Env {
			if v == e {
				return true
			}
		}
		return false
	}
	for _, e := range []string{"name=O\"Brien", "db=mongo", "tag=from-env", "GLOBAL_API_KEY=k1", "MONGO_HOST=mdb", "MONGO_PASSWORD=s3cret", "JOBRUNR_DB_DRIVER=mongodb"} {
		if !has(e) {
			t.Errorf("env lacks %q: %v", e, r.Env)
		}
	}

	// A connection parameter must not be able to override the connection.
	r, err = tool.RenderMongosh(map[string]any{"name": "x", "db": "mongo", "MONGO_HOST": "evil"}, nil, mongoResolver)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range r.Env {
		if e == "MONGO_HOST=evil" {
			t.Fatal("parameter overrode the connection")
		}
	}

	for _, db := range []string{"pg", "maria", "lite", "duck"} {
		_, err = tool.RenderMongosh(map[string]any{"name": "x", "db": db}, nil, mongoResolver)
		if err == nil || !strings.Contains(err.Error(), "can only use MongoDB connections") {
			t.Errorf("%s: err = %v", db, err)
		}
	}
	if _, err = tool.RenderMongosh(map[string]any{"name": "x", "db": "nope"}, nil, mongoResolver); err == nil || !strings.Contains(err.Error(), `"nope" does not exist`) {
		t.Fatalf("missing connection: %v", err)
	}
	if _, err := tool.Render(map[string]any{}, nil); err == nil || !strings.Contains(err.Error(), "RenderMongosh") {
		t.Fatalf("Render must point at RenderMongosh: %v", err)
	}
}

func TestValidateMongoshTool(t *testing.T) {
	ok := Tool{Title: "t", Mongosh: "print(1)\r\nprint(2)", Connection: "mongo", Shell: "bash", CSV: true}
	if err := validate(&ok); err != nil || ok.Shell != "" || ok.CSV || ok.Mongosh != "print(1)\nprint(2)" {
		t.Fatalf("err=%v tool=%+v", err, ok)
	}
	for name, bad := range map[string]Tool{
		"no connection": {Title: "t", Mongosh: "print(1)"},
		"command":       {Title: "t", Mongosh: "print(1)", Connection: "c", Command: "ls"},
		"script":        {Title: "t", Mongosh: "print(1)", Connection: "c", Script: "echo hi"},
		"sql":           {Title: "t", Mongosh: "print(1)", Connection: "c", SQL: "select 1"},
		"js":            {Title: "t", Mongosh: "print(1)", Connection: "c", JS: "1"},
		"js+sql wins":   {Title: "t", JS: "1", Connection: "c", SQL: "select 1"},
		"bad param drv": {Title: "t", Mongosh: "print(1)", Connection: "c", ToolParameters: []ToolParameter{{ParamName: "d", ParamType: "connection", ParamDriver: "postgres"}}},
	} {
		if err := validate(&bad); !errors.Is(err, ErrInvalidTool) {
			t.Errorf("%s: accepted", name)
		}
	}
	// A blank driver filter on a connection parameter becomes mongodb.
	p := Tool{Title: "t", Mongosh: "print(1)", Connection: "{{.db}}", ToolParameters: []ToolParameter{{ParamName: "db", ParamType: "connection"}}}
	if err := validate(&p); err != nil || p.ToolParameters[0].ParamDriver != "mongodb" {
		t.Fatalf("err=%v params=%+v", err, p.ToolParameters)
	}
	// Other tools keep their free choice of driver.
	q := Tool{Title: "t", SQL: "select 1", Connection: "{{.db}}", ToolParameters: []ToolParameter{{ParamName: "db", ParamType: "connection"}}}
	if err := validate(&q); err != nil || q.ToolParameters[0].ParamDriver != "" {
		t.Fatalf("sql tool changed: err=%v %+v", err, q.ToolParameters)
	}
}

func TestMongoshStaticConnectionCheckedOnSave(t *testing.T) {
	old := ConnectionDriverLookup
	ConnectionDriverLookup = func(name string) (string, bool) {
		switch name {
		case "mongo":
			return "mongodb", true
		case "pg":
			return "postgres", true
		}
		return "", false
	}
	t.Cleanup(func() { ConnectionDriverLookup = old })
	for conn, wantErr := range map[string]bool{"mongo": false, "pg": true, "{{.db}}": false, "unknown-yet": false} {
		tool := Tool{Title: "t", Mongosh: "print(1)", Connection: conn}
		if err := validate(&tool); (err != nil) != wantErr {
			t.Errorf("connection %q: err = %v, want error %v", conn, err, wantErr)
		}
	}
}

func TestMongoshFileAndHooks(t *testing.T) {
	dir := useTempToolsDir(t)
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "idx.js"), []byte("db.c.createIndex({a: 1})\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteToolFile("idx", Tool{Title: "Idx", MongoshFile: "scripts/idx.js", Connection: "mongo"}, true); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "idx.tool.yaml"))
	if !strings.Contains(string(raw), "mongosh_file: scripts/idx.js") || strings.Contains(string(raw), "createIndex") {
		t.Fatalf("file reference not kept alone:\n%s", raw)
	}
	tf, err := ReadToolFile("idx")
	if err != nil || !tf.IsMongosh() || strings.TrimSpace(tf.Mongosh) != "db.c.createIndex({a: 1})" {
		t.Fatalf("tf = %+v, %v", tf, err)
	}
	r, err := tf.Tool.RenderMongosh(nil, nil, mongoResolver)
	if err != nil || !strings.Contains(r.Command, "createIndex") {
		t.Fatalf("render: %+v %v", r, err)
	}
	// inline and file together are refused
	if err := WriteToolFile("both", Tool{Title: "B", Mongosh: "print(1)", MongoshFile: "scripts/idx.js", Connection: "mongo"}, true); !errors.Is(err, ErrInvalidTool) {
		t.Fatalf("both: %v", err)
	}
	// mongosh is not an event script language
	for _, lang := range []string{"mongosh"} {
		bad := Tool{Title: "t", Command: "ls", Before: EventScript{Lang: lang, Script: "print(1)"}}
		if err := validate(&bad); !errors.Is(err, ErrInvalidTool) {
			t.Errorf("before lang %s accepted", lang)
		}
		g := GlobalHooks{After: EventScript{Lang: lang, Script: "print(1)"}}
		if err := WriteGlobalHooks(g); err == nil {
			t.Errorf("global hook lang %s accepted", lang)
		}
	}
}
