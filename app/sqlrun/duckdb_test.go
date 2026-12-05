package sqlrun

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDuckEnvRoundTrip(t *testing.T) {
	in := Conn{Driver: DriverDuckDB, Database: "/data/x.duckdb"}
	got, ok := ConnFromEnv(in.Env())
	if !ok || !reflect.DeepEqual(got, in) {
		t.Fatalf("round trip = %+v, %v", got, ok)
	}
}

func TestSplitDuckStatements(t *testing.T) {
	got := splitDuckStatements("select 'a;b'; -- c;\n select \"x;\"\"y\" /* ; */ ;;  ")
	want := []string{"select 'a;b'", "select \"x;\"\"y\""}
	if len(got) != 2 || got[0] != want[0] || !strings.HasPrefix(got[1], "select \"x;\"\"y\"") {
		t.Fatalf("got %q", got)
	}
}

func runDuck(t *testing.T, c Conn, script string) (string, error) {
	t.Helper()
	var out []string
	err := Run(context.Background(), c, script, func(l string) { out = append(out, l) })
	return strings.Join(out, "\n"), err
}

func TestRunDuckDBFile(t *testing.T) {
	c := Conn{Driver: DriverDuckDB, Database: filepath.Join(t.TempDir(), "t.duckdb")}
	out, err := runDuck(t, c, `CREATE TABLE t(id INTEGER, name VARCHAR);
INSERT INTO t VALUES (1, 'a;b'), (2, NULL);
SELECT * FROM t ORDER BY id;`)
	if err != nil {
		t.Fatalf("err = %v\n%s", err, out)
	}
	for _, want := range []string{"OK, 2 rows affected", "a;b", "NULL", "id", "name"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	// Data persists across runs (a new connection to the same file).
	out, err = runDuck(t, c, "SHOW TABLES")
	if err != nil || !strings.Contains(out, "t") {
		t.Fatalf("SHOW TABLES err=%v\n%s", err, out)
	}
}

func TestRunDuckDBMemoryAndErrors(t *testing.T) {
	c := Conn{Driver: DriverDuckDB, Database: ":memory:"}
	out, err := runDuck(t, c, "CREATE TEMP TABLE x AS SELECT 42 AS n; SELECT n FROM x")
	if err != nil || !strings.Contains(out, "42") {
		t.Fatalf("err=%v\n%s", err, out)
	}
	out, err = runDuck(t, c, "SELECT * FROM missing_table")
	if err == nil || !strings.Contains(out, "ERROR") {
		t.Fatalf("expected SQL error, got err=%v\n%s", err, out)
	}
	if _, err = runDuck(t, Conn{Driver: DriverDuckDB}, "SELECT 1"); err == nil {
		t.Fatal("expected error for empty database path")
	}
}

func TestDuckDBEscapeStringLiteral(t *testing.T) {
	out, err := runDuck(t, Conn{Driver: DriverDuckDB, Database: ":memory:"}, `SELECT E'a\\b''c' AS v`)
	if err != nil || !strings.Contains(out, `a\b'c`) {
		t.Fatalf("err=%v\n%s", err, out)
	}
}
