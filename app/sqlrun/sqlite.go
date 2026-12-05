package sqlrun

import (
	"context"
	"strings"

	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver (pure Go)
)

// sqliteEnv exports a SQLite connection. Only the database file applies.
func (c Conn) sqliteEnv() []string {
	return []string{
		"JOBRUNR_DB_DRIVER=" + DriverSQLite,
		"SQLITE_DATABASE=" + c.Database,
	}
}

func sqliteFromEnv(env []string) (Conn, bool) {
	c := Conn{Driver: DriverSQLite}
	found := false
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == "SQLITE_DATABASE" {
			c.Database, found = v, true
		}
	}
	return c, found
}

func runSQLite(ctx context.Context, c Conn, script string, emit func(string)) error {
	return runEmbedded(ctx, "sqlite", "SQLite", c, script, emit)
}
