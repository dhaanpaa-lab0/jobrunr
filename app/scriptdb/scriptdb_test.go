package scriptdb

import (
	"context"
	"testing"

	"nexussds.com/jobrunr/app/sqlrun"
)

func TestQueryExec(t *testing.T) {
	sqlrun.DataDir = t.TempDir()
	env, _ := sqlrun.EncodeEmbedded(map[string]sqlrun.EmbeddedConn{
		"lite": {Driver: "sqlite", Database: "a.db"}, "duck": {Driver: "duckdb", Database: "a.duckdb"}})
	for _, name := range []string{"lite", "duck"} {
		s := NewSession(context.Background(), []string{env})
		if _, err := s.Exec(name, "CREATE TABLE t(id INTEGER, n VARCHAR)", nil); err != nil {
			t.Fatal(name, err)
		}
		if n, err := s.Exec(name, "INSERT INTO t VALUES (?, ?), (?, ?)", []any{int64(1), "a", int64(2), nil}); err != nil || n != 2 {
			t.Fatal(name, n, err)
		}
		rows, err := s.Query(name, "SELECT id, n FROM t WHERE id >= ? ORDER BY id", []any{int64(1)})
		if err != nil || len(rows) != 2 || rows[0]["n"] != "a" || rows[1]["n"] != nil {
			t.Fatal(name, rows, err)
		}
		if n, _ := s.Exec(name, "DELETE FROM t WHERE id = 1", nil); n != 1 {
			t.Fatal(name, n)
		}
		s.Close()
	}
	s := NewSession(context.Background(), []string{env})
	defer s.Close()
	if _, err := s.Query("nope", "SELECT 1", nil); err == nil {
		t.Fatal("unknown connection accepted")
	}
}
