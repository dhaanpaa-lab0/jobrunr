package sqlrun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateDBName(t *testing.T) {
	for _, ok := range []string{":memory:", "a.db", "sub/a.db", "my data.sqlite"} {
		if err := ValidateDBName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "/etc/x.db", "../x.db", "a/../../x", "..", ".", "sub/", "C:\\x.db", "a?mode=ro", "a\nb"} {
		if err := ValidateDBName(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestDataPathStaysInDataDir(t *testing.T) {
	base := t.TempDir()
	DataDir = filepath.Join(base, "data")
	os.MkdirAll(DataDir, 0o755)
	os.Symlink(base, filepath.Join(DataDir, "link"))
	p, err := DataPath("sub/a.db")
	if err != nil || !strings.HasPrefix(p, DataDir) && !strings.Contains(p, "data") {
		t.Fatalf("%q %v", p, err)
	}
	if _, err := DataPath("link/evil.db"); err == nil {
		t.Fatal("symlink escape allowed")
	}
}

func TestRunSQLiteFileInDataDir(t *testing.T) {
	DataDir = t.TempDir()
	c := Conn{Driver: DriverSQLite, Database: "t.db"}
	out, err := runDuck(t, c, `CREATE TABLE t(id INTEGER, name TEXT); INSERT INTO t VALUES (1,'a;b'),(2,NULL); SELECT * FROM t ORDER BY id;`)
	if err != nil || !strings.Contains(out, "a;b") || !strings.Contains(out, "2 rows affected") {
		t.Fatalf("err=%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(DataDir, "t.db")); err != nil {
		t.Fatal("database file not created in the data folder")
	}
	env := c.Env()
	if got, ok := ConnFromEnv(env); !ok || got != c {
		t.Fatalf("env round trip: %+v", got)
	}
	if _, err := runDuck(t, Conn{Driver: DriverSQLite, Database: "/tmp/x.db"}, "SELECT 1"); err == nil {
		t.Fatal("absolute path should be refused")
	}
}

func TestSQLiteReturningPrintsRows(t *testing.T) {
	DataDir = t.TempDir()
	out, err := runDuck(t, Conn{Driver: DriverSQLite, Database: ":memory:"},
		`CREATE TABLE t(id INTEGER PRIMARY KEY, v TEXT); INSERT INTO t(v) VALUES ('a\b') RETURNING id, v; SELECT count(*) AS n FROM t`)
	if err != nil || !strings.Contains(out, `a\b`) || !strings.Contains(out, "id") {
		t.Fatalf("err=%v\n%s", err, out)
	}
}
