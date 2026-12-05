package toolmanager

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"text/template"

	"nexussds.com/jobrunr/app/queue"
	"nexussds.com/jobrunr/app/sqlrun"
)

// IsSQL reports whether the tool runs a SQL script instead of a process.
func (t *Tool) IsSQL() bool { return strings.TrimSpace(t.SQL) != "" }

// sqlLiteral quotes a value as a SQL string literal: {{.name | sqlq}} gives
// 'O”Brien'. Use it for every parameter placed into a statement.
func sqlLiteral(v interface{}) (string, error) {
	s := fmt.Sprint(v)
	if strings.ContainsRune(s, 0) {
		return "", errors.New("value contains a NUL character")
	}
	// Quotes are doubled. Backslashes only need care when the server has
	// standard_conforming_strings off, so such values use an escape string.
	if strings.Contains(s, `\`) {
		return "E'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", "''") + "'", nil
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'", nil
}

// sqliteLiteral quotes a value as a SQLite string literal. Backslash is an
// ordinary character there (no E” strings), so only quotes are doubled.
func sqliteLiteral(v interface{}) (string, error) {
	s := fmt.Sprint(v)
	if strings.ContainsRune(s, 0) {
		return "", errors.New("value contains a NUL character")
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'", nil
}

// mariaLiteral quotes a value as a MariaDB string literal. Backslash is an
// escape character there, so it is doubled along with the quote.
func mariaLiteral(v interface{}) (string, error) {
	s := fmt.Sprint(v)
	if strings.ContainsRune(s, 0) {
		return "", errors.New("value contains a NUL character")
	}
	return "'" + strings.NewReplacer(`\`, `\\`, "'", "''").Replace(s) + "'", nil
}

// mariaIdent quotes a value as a MariaDB identifier using backticks.
func mariaIdent(v interface{}) (string, error) {
	s := fmt.Sprint(v)
	if s == "" || strings.ContainsRune(s, 0) {
		return "", errors.New("invalid identifier")
	}
	return "`" + strings.ReplaceAll(s, "`", "``") + "`", nil
}

// jsonLiteral quotes a value as a JSON string: {{.name | jsonq}} gives "O'Brien".
// MongoDB scripts are JSON, so sqlq and sqlid behave like jsonq there.
func jsonLiteral(v interface{}) (string, error) {
	b, err := json.Marshal(fmt.Sprint(v))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// sqlIdent quotes a value as a SQL identifier: {{.table | sqlid}} gives "my ""t""" (backticks on MariaDB).
func sqlIdent(v interface{}) (string, error) {
	s := fmt.Sprint(v)
	if s == "" || strings.ContainsRune(s, 0) {
		return "", errors.New("invalid identifier")
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`, nil
}

// ConnectionResolver turns a stored connection name into the environment
// entries (see sqlrun.Conn.Env) the SQL job runs with.
type ConnectionResolver func(name string) ([]string, error)

// RenderSQL builds a SQL job. The sql text and the connection name are
// templates over the parameters and globals, like commands. Insert values with
// {{.p | sqlq}} (string literal) or {{.p | sqlid}} (identifier); a bare
// {{.p}} is pasted in as-is.
func (t *Tool) RenderSQL(args map[string]interface{}, globals map[string]string, resolve ConnectionResolver) (Rendered, error) {
	if t.fileErr != nil {
		return Rendered{}, t.fileErr
	}
	if !t.IsSQL() {
		return Rendered{}, fmt.Errorf("tool %q is not a SQL tool", t.Title)
	}
	timeout, err := t.timeoutDuration()
	if err != nil {
		return Rendered{}, err
	}
	args = t.withEnvDefaults(args, osLookup)
	name, err := renderTemplate(t.Connection, args, globals)
	if err != nil {
		return Rendered{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return Rendered{}, errors.New("choose a database connection")
	}
	env, err := resolve(name)
	if err != nil {
		if errors.Is(err, queue.ErrConnNotFound) {
			return Rendered{}, fmt.Errorf("database connection %q does not exist (add it under Connections)", name)
		}
		return Rendered{}, err
	}
	// Quote values for the dialect of the connection the script runs against.
	funcs := template.FuncMap{"sqlq": sqlLiteral, "sqlid": sqlIdent}
	if conn, ok := sqlrun.ConnFromEnv(env); ok {
		switch conn.Driver {
		case sqlrun.DriverMariaDB:
			funcs = template.FuncMap{"sqlq": mariaLiteral, "sqlid": mariaIdent}
		case sqlrun.DriverMongoDB:
			funcs = template.FuncMap{"sqlq": jsonLiteral, "sqlid": jsonLiteral}
		case sqlrun.DriverSQLite:
			funcs = template.FuncMap{"sqlq": sqliteLiteral, "sqlid": sqlIdent}
		}
	}
	script, err := renderTemplateFuncs(t.SQL, args, globals, funcs)
	if err != nil {
		return Rendered{}, err
	}
	return Rendered{Command: script, Shell: queue.ShellSQL, Timeout: timeout, Env: env, CSV: t.CSV}, nil
}
