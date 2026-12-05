package sqlrun

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	_ "github.com/marcboeker/go-duckdb/v2" // registers the "duckdb" database/sql driver (CGO)
)

// duckEnv exports a DuckDB connection. Only the database file path applies.
func (c Conn) duckEnv() []string {
	return []string{
		"JOBRUNR_DB_DRIVER=" + DriverDuckDB,
		"DUCKDB_DATABASE=" + c.Database,
	}
}

func duckFromEnv(env []string) (Conn, bool) {
	c := Conn{Driver: DriverDuckDB}
	found := false
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == "DUCKDB_DATABASE" {
			c.Database, found = v, true
		}
	}
	return c, found
}

// runDuckDB runs a DuckDB script. Statements run one after another on a single
// connection (so temporary tables and SET carry over), stopping at the first
// error. Row-returning statements print as tables; others print "OK".
func runDuckDB(ctx context.Context, c Conn, script string, emit func(string)) error {
	return runEmbedded(ctx, "duckdb", "DuckDB", c, script, emit)
}

// runEmbedded runs a script against a SQLite or DuckDB file in DataDir.
func runEmbedded(ctx context.Context, driver, label string, c Conn, script string, emit func(string)) error {
	file, err := DataPath(c.Database)
	if err != nil {
		return fmt.Errorf("invalid connection: %w", err)
	}
	db, err := sql.Open(driver, file)
	if err != nil {
		return fmt.Errorf("invalid connection: %w", err)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("cannot open %s database %s: %w", label, c.Database, err)
	}
	defer conn.Close()

	for i, stmt := range splitDuckStatements(script) {
		if i > 0 {
			emit("")
		}
		if err := runDuckStatement(ctx, conn, stmt, emit); err != nil {
			emit("ERROR:  " + err.Error())
			return errors.New("SQL failed: " + err.Error())
		}
	}
	return nil
}

var returningRe = regexp.MustCompile(`(?i)\breturning\b`)

// duckReturnsRows guesses from the first keyword whether a statement produces
// a result set (and so must be queried rather than executed).
func duckReturnsRows(stmt string) bool {
	switch w := strings.ToUpper(firstWord(stmt)); w {
	case "INSERT", "UPDATE", "DELETE", "REPLACE":
		return returningRe.MatchString(stmt) // ... RETURNING produces rows
	case "SELECT", "SHOW", "DESCRIBE", "DESC", "EXPLAIN", "WITH", "VALUES", "TABLE", "FROM",
		"PRAGMA", "SUMMARIZE", "CALL", "(":
		return true
	}
	return false
}

func runDuckStatement(ctx context.Context, conn *sql.Conn, stmt string, emit func(string)) error {
	if !duckReturnsRows(stmt) {
		res, err := conn.ExecContext(ctx, stmt)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err == nil && n >= 0 {
			if n == 1 {
				emit("OK, 1 row affected")
			} else {
				emit(fmt.Sprintf("OK, %d rows affected", n))
			}
		} else {
			emit("OK")
		}
		return nil
	}
	rows, err := conn.QueryContext(ctx, stmt)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	var out [][]*string
	total := 0
	csvBegin(ctx, cols)
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		total++
		if total > MaxRows && !csvEnabled(ctx) {
			continue // keep counting, but do not hold the rows
		}
		row := make([]*string, len(cols))
		for i, v := range vals {
			if v == nil {
				continue
			}
			var s string
			switch t := v.(type) {
			case []byte:
				s = string(t)
			default:
				s = fmt.Sprint(t)
			}
			row[i] = &s
		}
		csvRow(ctx, row)
		if total <= MaxRows {
			out = append(out, row)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, l := range Table(cols, out, total) {
		emit(l)
	}
	return csvEnd(ctx, emit)
}

// splitDuckStatements splits a script on semicolons, ignoring semicolons inside
// '...' strings, "..." identifiers (a doubled quote escapes; backslash does
// not, as in standard SQL) and -- or /* */ comments. Comment-only fragments are
// dropped.
func splitDuckStatements(script string) []string {
	var stmts []string
	var cur strings.Builder
	meaningful := false
	flush := func() {
		if meaningful {
			stmts = append(stmts, strings.TrimSpace(cur.String()))
		}
		cur.Reset()
		meaningful = false
	}
	r := []rune(script)
	for i := 0; i < len(r); i++ {
		ch := r[i]
		switch {
		case ch == '\'' || ch == '"':
			meaningful = true
			cur.WriteRune(ch)
			for i++; i < len(r); i++ {
				cur.WriteRune(r[i])
				if r[i] == ch {
					if i+1 < len(r) && r[i+1] == ch { // doubled quote
						i++
						cur.WriteRune(r[i])
						continue
					}
					break
				}
			}
		case ch == '-' && i+1 < len(r) && r[i+1] == '-':
			for i < len(r) && r[i] != '\n' {
				i++
			}
			cur.WriteRune('\n')
		case ch == '/' && i+1 < len(r) && r[i+1] == '*':
			j := i + 2
			for j+1 < len(r) && !(r[j] == '*' && r[j+1] == '/') {
				j++
			}
			cur.WriteRune(' ')
			i = min(j+2, len(r)) - 1
		case ch == ';':
			flush()
		default:
			if ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' {
				meaningful = true
			}
			cur.WriteRune(ch)
		}
	}
	flush()
	return stmts
}
