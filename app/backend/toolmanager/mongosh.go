package toolmanager

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"nexussds.com/jobrunr/app/queue"
	"nexussds.com/jobrunr/app/sqlrun"
)

// IsMongosh reports whether the tool runs a MongoDB Shell (mongosh) script.
func (t *Tool) IsMongosh() bool { return strings.TrimSpace(t.Mongosh) != "" }

// ConnectionDriverLookup reports the driver of a stored connection and whether
// it exists. The backend sets it so a mongosh tool that names a stored
// connection can be checked when it is saved, not only when it runs.
var ConnectionDriverLookup func(name string) (driver string, found bool)

// checkMongoshConnection rejects a stored non-MongoDB connection named by a
// mongosh tool. Names that are templates ({{.db}}) can only be checked when
// the tool runs, and a missing connection is reported then too.
func (t *Tool) checkMongoshConnection() error {
	name := strings.TrimSpace(t.Connection)
	if name == "" || strings.Contains(name, "{{") || ConnectionDriverLookup == nil {
		return nil
	}
	driver, found := ConnectionDriverLookup(name)
	if !found {
		return nil
	}
	if d, _ := sqlrun.NormalizeDriver(driver); d != sqlrun.DriverMongoDB {
		return fmt.Errorf("mongosh tools can only use MongoDB connections (connection %q uses %s)", name, d)
	}
	return nil
}

// RenderMongosh builds a mongosh job. The script and the connection name are
// templates over the parameters and globals; prefer reading values from
// process.env.<param> (parameters) and process.env.GLOBAL_<KEY> (globals),
// which can never alter the script, or insert them with {{.p | jsonq}}.
// The connection must be a stored MongoDB connection; its details travel in the
// job's Env, which is never shown to clients.
func (t *Tool) RenderMongosh(args map[string]any, globals map[string]string, resolve ConnectionResolver) (Rendered, error) {
	if t.fileErr != nil {
		return Rendered{}, t.fileErr
	}
	if !t.IsMongosh() {
		return Rendered{}, fmt.Errorf("tool %q is not a mongosh tool", t.Title)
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
		return Rendered{}, errors.New("choose a MongoDB connection")
	}
	connEnv, err := resolve(name)
	if err != nil {
		if errors.Is(err, queue.ErrConnNotFound) {
			return Rendered{}, fmt.Errorf("database connection %q does not exist (add it under Connections)", name)
		}
		return Rendered{}, err
	}
	conn, ok := sqlrun.ConnFromEnv(connEnv)
	if !ok {
		return Rendered{}, fmt.Errorf("database connection %q is not usable", name)
	}
	if d, _ := sqlrun.NormalizeDriver(conn.Driver); d != sqlrun.DriverMongoDB {
		return Rendered{}, fmt.Errorf("mongosh tools can only use MongoDB connections (connection %q uses %s)", name, d)
	}
	script, err := renderTemplate(t.Mongosh, args, globals)
	if err != nil {
		return Rendered{}, err
	}
	// Parameters and globals reach the script as environment variables; the
	// connection follows, so it wins over a parameter of the same name.
	var env []string
	for k, v := range args {
		if envNamePattern.MatchString(k) && k != GlobalsKey && k != EnvKey && !sqlrun.MongoConnEnvKeys[k] {
			env = append(env, k+"="+fmt.Sprint(v))
		}
	}
	for k, v := range globals {
		env = append(env, "GLOBAL_"+strings.ToUpper(envInvalidChars.ReplaceAllString(k, "_"))+"="+v)
	}
	sort.Strings(env)
	env = append(env, connEnv...)
	return Rendered{Command: script, Shell: queue.ShellMongosh, Timeout: timeout, Env: env}, nil
}
