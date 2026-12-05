package toolmanager

import (
	"errors"
	"strings"
	"testing"

	"nexussds.com/jobrunr/app/queue"
	"nexussds.com/jobrunr/app/sqlrun"
)

func resolver(name string) ([]string, error) {
	if name != "main" {
		return nil, queue.ErrConnNotFound
	}
	return []string{"PGHOST=db"}, nil
}

func TestRenderSQL(t *testing.T) {
	tool := &Tool{
		Title:      "t",
		SQL:        "SELECT * FROM {{.tbl | sqlid}} WHERE name = {{.name | sqlq}}",
		Connection: "{{.db}}",
		Timeout:    "30s",
	}
	r, err := tool.RenderSQL(map[string]interface{}{"tbl": `we"ird`, "name": `O'Brien\x`, "db": "main"}, nil, resolver)
	if err != nil {
		t.Fatal(err)
	}
	want := `SELECT * FROM "we""ird" WHERE name = E'O''Brien\\x'`
	if r.Command != want || r.Shell != queue.ShellSQL || r.Timeout.Seconds() != 30 || len(r.Env) != 1 {
		t.Fatalf("got %+v", r)
	}

	_, err = tool.RenderSQL(map[string]interface{}{"tbl": "a", "name": "b", "db": "nope"}, nil, resolver)
	if err == nil || !strings.Contains(err.Error(), `"nope" does not exist`) {
		t.Fatalf("err = %v", err)
	}
	if _, err := tool.Render(map[string]interface{}{}, nil); err == nil {
		t.Fatal("Render must refuse SQL tools")
	}
}

func TestValidateSQLTool(t *testing.T) {
	ok := Tool{Title: "t", SQL: "select 1", Connection: "main", Shell: "bash"}
	if err := validate(&ok); err != nil || ok.Shell != "" {
		t.Fatalf("err=%v shell=%q", err, ok.Shell)
	}
	for _, bad := range []Tool{
		{Title: "t", SQL: "select 1"},                                     // no connection
		{Title: "t", SQL: "select 1", Connection: "c", Command: "ls"},     // mixed
		{Title: "t", SQL: "select 1", Connection: "c", Script: "echo hi"}, // mixed
	} {
		if err := validate(&bad); !errors.Is(err, ErrInvalidTool) {
			t.Errorf("accepted %+v", bad)
		}
	}
	plain := Tool{Title: "t", Command: "ls", Connection: "stale"}
	if err := validate(&plain); err != nil || plain.Connection != "" {
		t.Fatalf("err=%v conn=%q", err, plain.Connection)
	}
}

func TestRenderSQLMariaDBQuoting(t *testing.T) {
	tool := &Tool{Title: "m", Connection: "m", SQL: `SELECT {{.v | sqlq}} FROM {{.t | sqlid}}`}
	r, err := tool.RenderSQL(map[string]interface{}{"v": `a\b'c`, "t": "my`t"}, nil,
		func(string) ([]string, error) { return sqlrun.Conn{Driver: sqlrun.DriverMariaDB, Host: "h"}.Env(), nil })
	if err != nil {
		t.Fatal(err)
	}
	if want := "SELECT 'a\\\\b''c' FROM `my``t`"; r.Command != want {
		t.Fatalf("got %q want %q", r.Command, want)
	}
}

func TestRenderSQLMongoQuoting(t *testing.T) {
	tool := &Tool{Title: "m", Connection: "m", SQL: `{"collection":"orders","pipeline":[{"$match":{"customer":{{.c | sqlq}}}}]}`}
	r, err := tool.RenderSQL(map[string]interface{}{"c": `a"b\`}, nil,
		func(string) ([]string, error) { return sqlrun.Conn{Driver: sqlrun.DriverMongoDB, Host: "h"}.Env(), nil })
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"collection":"orders","pipeline":[{"$match":{"customer":"a\"b\\"}}]}`; r.Command != want {
		t.Fatalf("got %q want %q", r.Command, want)
	}
}

func TestRenderSQLDuckDBQuoting(t *testing.T) {
	tool := &Tool{Title: "d", Connection: "d", SQL: `SELECT {{.v | sqlq}} FROM {{.t | sqlid}}`}
	r, err := tool.RenderSQL(map[string]interface{}{"v": `a\b'c`, "t": `my"t`}, nil,
		func(string) ([]string, error) {
			return sqlrun.Conn{Driver: sqlrun.DriverDuckDB, Database: ":memory:"}.Env(), nil
		})
	if err != nil {
		t.Fatal(err)
	}
	// DuckDB supports E'' escape strings, so the PostgreSQL quoting works as-is.
	if want := `SELECT E'a\\b''c' FROM "my""t"`; r.Command != want {
		t.Fatalf("got %q want %q", r.Command, want)
	}
}

func TestRenderSQLSQLiteQuoting(t *testing.T) {
	tool := &Tool{Title: "d", Connection: "s", SQL: `SELECT {{.v | sqlq}} FROM {{.t | sqlid}}`}
	r, err := tool.RenderSQL(map[string]interface{}{"v": `a\b'c`, "t": `my"t`}, nil,
		func(string) ([]string, error) {
			return sqlrun.Conn{Driver: sqlrun.DriverSQLite, Database: "x.db"}.Env(), nil
		})
	if err != nil {
		t.Fatal(err)
	}
	// SQLite has no E'' strings: a backslash is literal.
	if want := `SELECT 'a\b''c' FROM "my""t"`; r.Command != want {
		t.Fatalf("got %q want %q", r.Command, want)
	}
}
