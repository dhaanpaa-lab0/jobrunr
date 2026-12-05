// Package scriptdb gives scripts (Lua and JavaScript tools) access to the
// stored SQLite and DuckDB connections. Scripts name a connection; the files
// themselves always live in the data folder (see sqlrun.DataPath).
package scriptdb

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"nexussds.com/jobrunr/app/sqlrun"
)

// MaxRows caps what Query returns, so a runaway SELECT cannot exhaust memory.
const MaxRows = 100000

// Session holds the databases a script has opened; Close ends them.
type Session struct {
	ctx   context.Context
	conns map[string]sqlrun.EmbeddedConn
	dbs   map[string]*sql.DB
}

// NewSession makes a session over the connections listed in a job's Env.
func NewSession(ctx context.Context, env []string) *Session {
	return &Session{ctx: ctx, conns: sqlrun.DecodeEmbedded(env), dbs: map[string]*sql.DB{}}
}

// Names lists the connections a script may use.
func (s *Session) Names() []string {
	names := make([]string, 0, len(s.conns))
	for n := range s.conns {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (s *Session) Close() {
	for _, db := range s.dbs {
		db.Close()
	}
}

func (s *Session) open(name string) (*sql.DB, error) {
	if db, ok := s.dbs[name]; ok {
		return db, nil
	}
	c, ok := s.conns[name]
	if !ok {
		avail := "none are defined"
		if n := s.Names(); len(n) > 0 {
			avail = "available: " + strings.Join(n, ", ")
		}
		return nil, fmt.Errorf("unknown SQLite/DuckDB connection %q (%s)", name, avail)
	}
	file, err := sqlrun.DataPath(c.Database)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open(c.Driver, file)
	if err != nil {
		return nil, err
	}
	// One connection: an in-memory database is per connection, and a script
	// runs one statement at a time anyway.
	db.SetMaxOpenConns(1)
	if err := db.PingContext(s.ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("cannot open %s database %s: %w", c.Driver, c.Database, err)
	}
	s.dbs[name] = db
	return db, nil
}

// Query runs a statement that returns rows (SELECT, or INSERT ... RETURNING)
// and returns one map per row. Values are nil, bool, int64, float64 or string.
func (s *Session) Query(name, query string, params []any) ([]map[string]any, error) {
	db, err := s.open(name)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(s.ctx, query, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		if len(out) >= MaxRows {
			return nil, fmt.Errorf("query returned more than %d rows; add a LIMIT", MaxRows)
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			row[c] = plain(vals[i])
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// Exec runs a statement that changes data (INSERT, UPDATE, DELETE, DDL) and
// returns the number of rows affected.
func (s *Session) Exec(name, query string, params []any) (int64, error) {
	db, err := s.open(name)
	if err != nil {
		return 0, err
	}
	res, err := db.ExecContext(s.ctx, query, params...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, nil
	}
	return n, nil
}

// plain reduces a driver value to something both scripting languages handle.
func plain(v any) any {
	switch t := v.(type) {
	case nil, bool, int64, float64, string:
		return t
	case []byte:
		return string(t)
	case time.Time:
		return t.Format(time.RFC3339Nano)
	case int:
		return int64(t)
	case int8:
		return int64(t)
	case int16:
		return int64(t)
	case int32:
		return int64(t)
	case uint8:
		return int64(t)
	case uint16:
		return int64(t)
	case uint32:
		return int64(t)
	case float32:
		return float64(t)
	}
	return fmt.Sprint(v)
}
