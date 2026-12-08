package sqlrun

import (
	"context"
	"errors"
	"fmt"
	"os/user"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// Database drivers a Conn can use.
const (
	DriverPostgres = "postgres"
	DriverMariaDB  = "mariadb"
	DriverMongoDB  = "mongodb"
	DriverDuckDB   = "duckdb"
	DriverSQLite   = "sqlite"
)

// NormalizeDriver maps an empty driver to PostgreSQL (older stored
// connections have none) and reports whether the driver is supported.
func NormalizeDriver(d string) (string, bool) {
	switch d {
	case "", DriverPostgres:
		return DriverPostgres, true
	case DriverMariaDB, DriverMongoDB, DriverDuckDB, DriverSQLite:
		return d, true
	}
	return d, false
}

// Conn identifies a PostgreSQL, MariaDB or MongoDB server and database.
type Conn struct {
	Driver     string // DriverPostgres (default) or DriverMariaDB
	Host       string
	Port       int
	Database   string
	User       string
	Password   string
	AuthSource string // MongoDB only: database holding the user; empty = admin
	OSAuth     bool   // log in as the server's OS user, no password; empty Host = local socket
	SSLMode    string // disable, allow, prefer, require, verify-ca, verify-full; empty = prefer
}

// envVars are the libpq variable names a Conn is exported as.
var envVars = [...]string{"PGHOST", "PGPORT", "PGDATABASE", "PGUSER", "PGPASSWORD", "PGSSLMODE"}

// Env exports the connection as KEY=VALUE entries (the libpq PG* variables),
// which is how it travels with a stored job.
func (c Conn) Env() []string {
	switch c.Driver {
	case DriverMariaDB:
		return c.mariaEnv()
	case DriverMongoDB:
		return c.mongoEnv()
	case DriverDuckDB:
		return c.duckEnv()
	case DriverSQLite:
		return c.sqliteEnv()
	}
	env := []string{
		"JOBRUNR_DB_OSAUTH=" + boolEnv(c.OSAuth),
		"PGHOST=" + c.Host,
		"PGDATABASE=" + c.Database,
		"PGUSER=" + c.User,
		"PGPASSWORD=" + c.Password,
	}
	if c.Port > 0 {
		env = append(env, fmt.Sprintf("PGPORT=%d", c.Port))
	}
	if c.SSLMode != "" {
		env = append(env, "PGSSLMODE="+c.SSLMode)
	}
	return env
}

// ConnFromEnv is the inverse of Env; it ignores unrelated entries.
func ConnFromEnv(env []string) (Conn, bool) {
	for _, kv := range env {
		switch kv {
		case "JOBRUNR_DB_DRIVER=" + DriverMariaDB:
			return mariaFromEnv(env)
		case "JOBRUNR_DB_DRIVER=" + DriverMongoDB:
			return mongoFromEnv(env)
		case "JOBRUNR_DB_DRIVER=" + DriverDuckDB:
			return duckFromEnv(env)
		case "JOBRUNR_DB_DRIVER=" + DriverSQLite:
			return sqliteFromEnv(env)
		}
	}
	var c Conn
	found := false
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "JOBRUNR_DB_OSAUTH":
			c.OSAuth = v == "1"
		case "PGHOST":
			c.Host, found = v, true
		case "PGPORT":
			fmt.Sscanf(v, "%d", &c.Port)
		case "PGDATABASE":
			c.Database = v
		case "PGUSER":
			c.User = v
		case "PGPASSWORD":
			c.Password = v
		case "PGSSLMODE":
			c.SSLMode = v
		}
	}
	return c, found
}

// config builds the driver configuration without reading the process
// environment, so the stored connection is the only thing that applies.
func (c Conn) config() (*pgconn.Config, error) {
	c, err := c.withOSUser()
	if err != nil {
		return nil, err
	}
	port := c.Port
	if port == 0 {
		port = 5432
	}
	sslmode := orDefault(c.SSLMode, "prefer")
	kv := []string{
		fmt.Sprintf("port=%d", port),
		"dbname=" + quote(c.Database),
		"user=" + quote(c.User),
		"password=" + quote(c.Password),
		"connect_timeout=15",
	}
	if c.Host == "" && c.OSAuth {
		// No host: pgconn searches the standard Unix socket directories.
		sslmode = "disable"
	} else {
		kv = append(kv, "host="+quote(orDefault(c.Host, "localhost")))
		if strings.HasPrefix(c.Host, "/") {
			sslmode = "disable" // Unix socket directory
		}
	}
	kv = append(kv, "sslmode="+quote(sslmode))
	return pgconn.ParseConfig(strings.Join(kv, " "))
}

func boolEnv(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// withOSUser fills in the user the server process runs as for OS-user logins
// (there is no password; the server trusts the socket peer's identity).
func (c Conn) withOSUser() (Conn, error) {
	if !c.OSAuth {
		return c, nil
	}
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return c, fmt.Errorf("cannot determine the current OS user: %v", err)
	}
	c.User, c.Password = u.Username, ""
	return c, nil
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// quote escapes a libpq keyword/value connection string value.
func quote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// Run executes a SQL script (one or more statements) and reports each result
// through emit, one line at a time: statements that return rows (SELECT,
// VALUES, SHOW, ... RETURNING) as a pretty table, everything else as its
// command tag (e.g. "INSERT 0 1"). Server NOTICE messages are included.
//
// The script is sent in a single simple-protocol request, so it runs as one
// implicit transaction: if a statement fails, the earlier ones are rolled back
// and the error is returned (after emitting any results that were produced).
func Run(ctx context.Context, c Conn, script string, emit func(line string)) error {
	if strings.TrimSpace(script) == "" {
		return errors.New("empty SQL script")
	}
	switch c.Driver {
	case DriverMariaDB:
		return runMariaDB(ctx, c, script, emit)
	case DriverMongoDB:
		return runMongoDB(ctx, c, script, emit)
	case DriverDuckDB:
		return runDuckDB(ctx, c, script, emit)
	case DriverSQLite:
		return runSQLite(ctx, c, script, emit)
	}
	cfg, err := c.config()
	if err != nil {
		return fmt.Errorf("invalid connection: %w", err)
	}
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		emit(n.Severity + ":  " + n.Message)
	}
	conn, err := pgconn.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("cannot connect to %s: %w", describe(c), err)
	}
	defer conn.Close(context.Background())

	results, err := conn.Exec(ctx, script).ReadAll()
	for i, r := range results {
		if i > 0 {
			emit("")
		}
		if cerr := emitResult(ctx, r, emit); cerr != nil && err == nil {
			err = cerr
		}
	}
	if err != nil {
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
			msg := "ERROR:  " + pgErr.Message
			if pgErr.Detail != "" {
				msg += "\nDETAIL:  " + pgErr.Detail
			}
			if pgErr.Hint != "" {
				msg += "\nHINT:  " + pgErr.Hint
			}
			for l := range strings.SplitSeq(msg, "\n") {
				emit(l)
			}
			return errors.New("SQL failed: " + pgErr.Message)
		}
		return err
	}
	return nil
}

func describe(c Conn) string {
	port := c.Port
	if port == 0 {
		port = 5432
	}
	if c.Host == "" && c.OSAuth || strings.HasPrefix(c.Host, "/") {
		return "local socket/" + c.Database
	}
	return fmt.Sprintf("%s:%d/%s", orDefault(c.Host, "localhost"), port, c.Database)
}

func emitResult(ctx context.Context, r *pgconn.Result, emit func(string)) error {
	if len(r.FieldDescriptions) == 0 {
		if tag := r.CommandTag.String(); tag != "" {
			emit(tag)
		}
		return nil
	}
	cols := make([]string, len(r.FieldDescriptions))
	for i, f := range r.FieldDescriptions {
		cols[i] = f.Name
	}
	rows := make([][]*string, len(r.Rows))
	for i, raw := range r.Rows {
		row := make([]*string, len(raw))
		for j, v := range raw {
			if v != nil {
				s := string(v)
				row[j] = &s
			}
		}
		rows[i] = row
	}
	for _, l := range Table(cols, rows, len(rows)) {
		emit(l)
	}
	if csvEnabled(ctx) {
		csvBegin(ctx, cols)
		for _, r := range rows {
			csvRow(ctx, r)
		}
		return csvEnd(ctx, emit)
	}
	return nil
}
