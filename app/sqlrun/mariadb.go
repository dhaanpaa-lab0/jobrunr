package sqlrun

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

const defaultMariaDBPort = 3306

// mariaEnv exports a MariaDB connection using the MYSQL_* variable names.
func (c Conn) mariaEnv() []string {
	env := []string{
		"JOBRUNR_DB_DRIVER=" + DriverMariaDB,
		"JOBRUNR_DB_OSAUTH=" + boolEnv(c.OSAuth),
		"MYSQL_HOST=" + c.Host,
		"MYSQL_DATABASE=" + c.Database,
		"MYSQL_USER=" + c.User,
		"MYSQL_PWD=" + c.Password,
	}
	if c.Port > 0 {
		env = append(env, fmt.Sprintf("MYSQL_TCP_PORT=%d", c.Port))
	}
	if c.SSLMode != "" {
		env = append(env, "JOBRUNR_DB_SSLMODE="+c.SSLMode)
	}
	return env
}

func mariaFromEnv(env []string) (Conn, bool) {
	c := Conn{Driver: DriverMariaDB}
	found := false
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "JOBRUNR_DB_OSAUTH":
			c.OSAuth = v == "1"
		case "MYSQL_HOST":
			c.Host, found = v, true
		case "MYSQL_TCP_PORT":
			fmt.Sscanf(v, "%d", &c.Port)
		case "MYSQL_DATABASE":
			c.Database = v
		case "MYSQL_USER":
			c.User = v
		case "MYSQL_PWD":
			c.Password = v
		case "JOBRUNR_DB_SSLMODE":
			c.SSLMode = v
		}
	}
	return c, found
}

// tlsValue maps the shared sslmode names onto the driver's tls setting.
func tlsValue(mode string) string {
	switch mode {
	case "disable":
		return "false"
	case "", "allow", "prefer":
		return "preferred"
	case "require":
		return "skip-verify" // encrypted, certificate not checked
	default: // verify-ca, verify-full
		return "true"
	}
}

// socketPaths are where MariaDB/MySQL servers commonly listen on Unix.
var socketPaths = []string{
	"/run/mysqld/mysqld.sock",
	"/var/run/mysqld/mysqld.sock",
	"/var/lib/mysql/mysql.sock",
	"/tmp/mysql.sock",
	"/opt/homebrew/var/mysql/mysql.sock",
	"/usr/local/var/mysql/mysql.sock",
	"/tmp/mysqld.sock",
}

// socketPath returns the Unix socket to use: the Host if it is a path,
// otherwise the first well-known location that exists.
func (c Conn) socketPath() (string, error) {
	if strings.HasPrefix(c.Host, "/") {
		return c.Host, nil
	}
	for _, p := range socketPaths {
		if st, err := os.Stat(p); err == nil && st.Mode()&os.ModeSocket != 0 {
			return p, nil
		}
	}
	return "", errors.New("no local MariaDB socket found; set Host to the socket path (e.g. /run/mysqld/mysqld.sock)")
}

func (c Conn) mariaConfig() (*mysql.Config, error) {
	c, err := c.withOSUser()
	if err != nil {
		return nil, err
	}
	cfg := mysql.NewConfig()
	cfg.User = c.User
	cfg.Passwd = c.Password
	cfg.DBName = c.Database
	cfg.Timeout = 15 * time.Second
	if c.localSocket() {
		sock, err := c.socketPath()
		if err != nil {
			return nil, err
		}
		cfg.Net, cfg.Addr = "unix", sock
		return cfg, nil
	}
	port := c.Port
	if port == 0 {
		port = defaultMariaDBPort
	}
	cfg.Net = "tcp"
	cfg.Addr = fmt.Sprintf("%s:%d", orDefault(c.Host, "localhost"), port)
	cfg.TLSConfig = tlsValue(c.SSLMode)
	return cfg, nil
}

// localSocket reports whether to connect over the Unix socket.
func (c Conn) localSocket() bool {
	return c.Host == "" && c.OSAuth || strings.HasPrefix(c.Host, "/")
}

func describeMaria(c Conn) string {
	if c.localSocket() {
		return "local socket/" + c.Database
	}
	port := c.Port
	if port == 0 {
		port = defaultMariaDBPort
	}
	return fmt.Sprintf("%s:%d/%s", orDefault(c.Host, "localhost"), port, c.Database)
}

// runMariaDB runs a MariaDB/MySQL script. The script is split into statements
// that run one after another on a single connection (so SET @var and temporary
// tables carry over), stopping at the first error. Row-returning statements
// print as tables; others print the affected-row count.
func runMariaDB(ctx context.Context, c Conn, script string, emit func(string)) error {
	cfg, err := c.mariaConfig()
	if err != nil {
		return fmt.Errorf("invalid connection: %w", err)
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return fmt.Errorf("invalid connection: %w", err)
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("cannot connect to %s: %w", describeMaria(c), err)
	}
	defer conn.Close()

	for i, stmt := range SplitStatements(script) {
		if i > 0 {
			emit("")
		}
		if err := runMariaStatement(ctx, conn, stmt, emit); err != nil {
			if me, ok := errors.AsType[*mysql.MySQLError](err); ok {
				emit(fmt.Sprintf("ERROR %d (%s): %s", me.Number, me.SQLState, me.Message))
				return errors.New("SQL failed: " + me.Message)
			}
			return err
		}
	}
	return nil
}

// returnsRows guesses from the first keyword whether a statement produces a
// result set (and so must be queried rather than executed).
func returnsRows(stmt string) bool {
	switch strings.ToUpper(firstWord(stmt)) {
	case "SELECT", "SHOW", "DESCRIBE", "DESC", "EXPLAIN", "WITH", "VALUES", "TABLE", "CALL",
		"HELP", "CHECK", "ANALYZE", "OPTIMIZE", "REPAIR", "CHECKSUM", "(":
		return true
	}
	return false
}

func firstWord(s string) string {
	s = strings.TrimLeft(s, " \t\r\n")
	if strings.HasPrefix(s, "(") {
		return "("
	}
	end := strings.IndexFunc(s, func(r rune) bool {
		return !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	})
	if end < 0 {
		return s
	}
	return s[:end]
}

func runMariaStatement(ctx context.Context, conn *sql.Conn, stmt string, emit func(string)) error {
	if !returnsRows(stmt) {
		res, err := conn.ExecContext(ctx, stmt)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 1 {
			emit("OK, 1 row affected")
		} else {
			emit(fmt.Sprintf("OK, %d rows affected", n))
		}
		return nil
	}
	rows, err := conn.QueryContext(ctx, stmt)
	if err != nil {
		return err
	}
	defer rows.Close()
	for set := 0; ; set++ {
		if set > 0 {
			emit("")
		}
		if err := emitMariaRows(ctx, rows, emit); err != nil {
			return err
		}
		if !rows.NextResultSet() {
			return rows.Err()
		}
	}
}

func emitMariaRows(ctx context.Context, rows *sql.Rows, emit func(string)) error {
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	if len(cols) == 0 {
		emit("OK")
		return nil
	}
	var out [][]*string
	total := 0
	csvBegin(ctx, cols)
	for rows.Next() {
		raw := make([]sql.RawBytes, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		total++
		if total > MaxRows && !csvEnabled(ctx) {
			continue // keep counting, but do not hold the rows
		}
		row := make([]*string, len(cols))
		for i, v := range raw {
			if v != nil {
				s := string(v)
				row[i] = &s
			}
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

// SplitStatements splits a script on semicolons, ignoring semicolons inside
// quotes, backtick identifiers and comments. Comment-only fragments are dropped.
// The mysql client's DELIMITER command is not supported.
func SplitStatements(script string) []string {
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
		case ch == '\'' || ch == '"' || ch == '`':
			meaningful = true
			cur.WriteRune(ch)
			for i++; i < len(r); i++ {
				cur.WriteRune(r[i])
				if r[i] == '\\' && ch != '`' && i+1 < len(r) {
					i++
					cur.WriteRune(r[i])
				} else if r[i] == ch {
					if i+1 < len(r) && r[i+1] == ch { // doubled quote
						i++
						cur.WriteRune(r[i])
						continue
					}
					break
				}
			}
		case ch == '#' || (ch == '-' && i+1 < len(r) && r[i+1] == '-' && (i+2 >= len(r) || r[i+2] == ' ' || r[i+2] == '\t' || r[i+2] == '\n' || r[i+2] == '\r')):
			for i < len(r) && r[i] != '\n' {
				i++
			}
			cur.WriteRune('\n')
		case ch == '/' && i+1 < len(r) && r[i+1] == '*':
			// Keep /*! ... */ and /*M! ... */ executable comments.
			exec := i+2 < len(r) && (r[i+2] == '!' || (r[i+2] == 'M' && i+3 < len(r) && r[i+3] == '!'))
			j := i + 2
			for j+1 < len(r) && !(r[j] == '*' && r[j+1] == '/') {
				j++
			}
			end := min(j+2, len(r))
			if exec {
				meaningful = true
				cur.WriteString(string(r[i:end]))
			} else {
				cur.WriteRune(' ')
			}
			i = end - 1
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
