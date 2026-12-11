package toolmanager

import (
	"fmt"
	"maps"
	"os"
	"regexp"
	"sort"
	"strings"
	"text/template"
	"time"

	"nexussds.com/jobrunr/app/queue"
)

type Tool struct {
	Title   string `yaml:"title" json:"title"`
	Command string `yaml:"command,omitempty" json:"command"`
	Script  string `yaml:"script,omitempty" json:"script"`
	Shell   string `yaml:"shell,omitempty" json:"shell"`
	// SQL is a PostgreSQL or MariaDB script (one or more statements) run against the stored
	// connection named by Connection. Queries print as pretty tables. Both
	// fields are templates; see RenderSQL.
	SQL string `yaml:"sql,omitempty" json:"sql,omitempty"`
	// CSV (SQL tools only) also saves every result set as a CSV file in the
	// server's output folder, downloadable from the UI and the job API.
	CSV        bool   `yaml:"csv,omitempty" json:"csv,omitempty"`
	Connection string `yaml:"connection,omitempty" json:"connection,omitempty"`
	// RemovedLua and RemovedLuaFile only exist to detect definitions that still
	// use the removed Lua support, so they can be rejected with a clear message.
	RemovedLua     string `yaml:"lua,omitempty" json:"lua,omitempty"`
	RemovedLuaFile string `yaml:"lua_file,omitempty" json:"lua_file,omitempty"`
	// JS is a JavaScript run in-process by an embedded interpreter (no shell
	// needed). Parameters are in `args`, global settings in `global`, and the
	// `fs` object reads and writes files in the ./storage folder.
	JS string `yaml:"js,omitempty" json:"js,omitempty"`
	// Mongosh is a MongoDB Shell script run with the mongosh program against the
	// stored MongoDB connection named by Connection; see RenderMongosh.
	Mongosh string `yaml:"mongosh,omitempty" json:"mongosh,omitempty"`
	// ScriptFile, SQLFile and JSFile take the multi-line script from a
	// file instead of inline text: a path relative to the tools folder, read each
	// time the tool is used. Use either the inline field or its file, not both.
	ScriptFile string `yaml:"script_file,omitempty" json:"script_file,omitempty"`
	SQLFile    string `yaml:"sql_file,omitempty" json:"sql_file,omitempty"`
	JSFile     string `yaml:"js_file,omitempty" json:"js_file,omitempty"`
	// MongoshFile is the mongosh equivalent: a script in the tools folder.
	MongoshFile string `yaml:"mongosh_file,omitempty" json:"mongosh_file,omitempty"`
	// Before and After are optional scripts (bash or js) that run around
	// the tool's own script. See EventScript.
	Before EventScript `yaml:"before,omitempty" json:"before,omitempty"`
	After  EventScript `yaml:"after,omitempty" json:"after,omitempty"`
	// BeforeFile runs before each CSV file is created in the output folder
	// (SQL/MongoDB tools with csv enabled). If it fails, the file is discarded
	// and the job fails. It also gets file_name, file_path and file_rows.
	BeforeFile EventScript `yaml:"before_file,omitempty" json:"before_file,omitempty"`
	// AfterFile runs after each CSV file has been created in the output folder.
	// If it fails, the error is added to the output but the file and the job's
	// status stay as they were. It gets file_name, file_path and file_rows.
	AfterFile EventScript `yaml:"after_file,omitempty" json:"after_file,omitempty"`
	fileErr   error       // problem reading a script file; reported by Render
	Timeout   string      `yaml:"timeout,omitempty" json:"timeout"` // e.g. "30s", "5m"; empty = no limit
	// DisableImmediate hides "Execute Immediate" for this tool: it can only be
	// queued (and the server refuses immediate runs of it).
	DisableImmediate bool `yaml:"disable_immediate,omitempty" json:"disable_immediate,omitempty"`
	// SubmitPasswordHash is a bcrypt hash; when set, running the tool (queued or
	// immediate, UI or API) requires the matching password. Never sent to clients;
	// managed with SetSubmitPassword.
	SubmitPasswordHash string          `yaml:"submit_password_hash,omitempty" json:"-"`
	ToolParameters     []ToolParameter `yaml:"tool_parameters" json:"tool_parameters"`
}

type ToolParameter struct {
	ParamName    string            `yaml:"param_name" json:"param_name"`
	ParamLabel   string            `yaml:"param_label" json:"param_label"`
	ParamOptions map[string]string `yaml:"param_options" json:"param_options"`
	// ParamEnv names a server environment variable that supplies the value
	// when the user leaves the field empty (or does not send it).
	ParamEnv string `yaml:"param_env,omitempty" json:"param_env,omitempty"`
	// ParamType selects a special input: "connection" shows a dropdown of the
	// stored database connections (the value is the connection name, for use as
	// `connection: "{{.param}}"`). Empty is a free-text field or, with
	// ParamOptions, a dropdown of fixed options.
	ParamType string `yaml:"param_type,omitempty" json:"param_type,omitempty"`
	// ParamDriver limits a connection dropdown to one driver (postgres,
	// mariadb, mongodb or duckdb); empty lists every connection. On a mongosh
	// tool it is always mongodb.
	ParamDriver string `yaml:"param_driver,omitempty" json:"param_driver,omitempty"`
}

// ParamTypeConnection is the ParamType of a stored-connection picker.
const ParamTypeConnection = "connection"

// GlobalsKey is the template variable under which global settings are exposed,
// e.g. {{.global.SERVER_IP}}.
const GlobalsKey = "global"

// EnvKey is the template variable under which the server's environment is
// exposed, e.g. {{.env.API_HOST}}. Like global, it is reserved.
const EnvKey = "env"

// Rendered is a tool ready to execute.
type Rendered struct {
	Command string        // command line, or the full script text when Shell is set
	Shell   string        // interpreter for scripts (run as `Shell -c Command`); empty for plain commands
	Timeout time.Duration // 0 = no limit
	Env     []string      // extra KEY=VALUE environment entries (parameters and globals)
	CSV     bool          // SQL jobs: save results as CSV
	// Before and After are the event scripts to run, in order: global before,
	// tool before; tool after, global after. Attached by backend.RenderCommand.
	Before, After []queue.Hook
	// BeforeFile are the scripts run before each CSV file is created: global,
	// then tool.
	BeforeFile []queue.Hook
	// AfterFile are the scripts run after each CSV file is created: tool, then global.
	AfterFile []queue.Hook
	// ToolName is the tool's ID (its upper-cased name), given to event scripts
	// as tool_name. Set by the caller for immediate runs; queued jobs carry it already.
	ToolName string
}

// DefaultShell is used for scripts that do not name an interpreter.
const DefaultShell = "sh"

var (
	envNamePattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	envInvalidChars  = regexp.MustCompile(`[^A-Za-z0-9_]`)
	shellNamePattern = regexp.MustCompile(`^[A-Za-z0-9_./+-]+$`)
)

// shellQuote quotes a value for safe use as a single word in a POSIX shell
// script: {{.host | sh}}.
func shellQuote(v any) string {
	return "'" + strings.ReplaceAll(fmt.Sprint(v), "'", `'\''`) + "'"
}

func (t *Tool) timeoutDuration() (time.Duration, error) {
	v := strings.TrimSpace(t.Timeout)
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid timeout %q: use a positive duration such as 30s or 5m", t.Timeout)
	}
	return d, nil
}

// Render builds the executable form of the tool. A tool defines either a
// single-line `command` (run directly, no shell) or a multi-line `script`
// (run by `shell -c`, default sh). Both are templates; see GetParsedCommand.
//
// Parameters are also exported to the process environment under their own name
// (when it is a valid identifier) and global settings as GLOBAL_<KEY>, which is
// the injection-safe way to use them in scripts: "$serverIP".
func (t *Tool) Render(args map[string]any, globals map[string]string) (Rendered, error) {
	if t.fileErr != nil {
		return Rendered{}, t.fileErr
	}
	if t.usesRemovedLua() {
		return Rendered{}, errLuaToolRemoved
	}
	hasCmd, hasScript := strings.TrimSpace(t.Command) != "", strings.TrimSpace(t.Script) != ""
	if t.IsJS() {
		return t.renderJS(args, globals)
	}
	if t.IsSQL() {
		return Rendered{}, fmt.Errorf("tool %q is a SQL tool; it needs a database connection (use RenderSQL)", t.Title)
	}
	if t.IsMongosh() {
		return Rendered{}, fmt.Errorf("tool %q is a mongosh tool; it needs a MongoDB connection (use RenderMongosh)", t.Title)
	}
	switch {
	case hasCmd && hasScript:
		return Rendered{}, fmt.Errorf("tool %q defines both command and script; use only one", t.Title)
	case !hasCmd && !hasScript:
		return Rendered{}, fmt.Errorf("tool %q defines neither command nor script", t.Title)
	}

	timeout, err := t.timeoutDuration()
	if err != nil {
		return Rendered{}, err
	}

	args = t.withEnvDefaults(args, os.LookupEnv)

	text := t.Command
	if hasScript {
		text = t.Script
	}
	out, err := renderTemplate(text, args, globals)
	if err != nil {
		return Rendered{}, err
	}
	r := Rendered{Command: out, Timeout: timeout}
	if hasScript {
		r.Shell = strings.TrimSpace(t.Shell)
		if r.Shell == "" {
			r.Shell = DefaultShell
		}
		if !shellNamePattern.MatchString(r.Shell) {
			return Rendered{}, fmt.Errorf("invalid shell %q", r.Shell)
		}
		for name, v := range args {
			if envNamePattern.MatchString(name) && name != GlobalsKey && name != EnvKey {
				r.Env = append(r.Env, name+"="+fmt.Sprint(v))
			}
		}
		for k, v := range globals {
			r.Env = append(r.Env, "GLOBAL_"+strings.ToUpper(envInvalidChars.ReplaceAllString(k, "_"))+"="+v)
		}
		sort.Strings(r.Env)
	}
	return r, nil
}

// withEnvDefaults returns args with each parameter that declares param_env and
// has no (or an empty) value filled from the environment. Variables that are
// unset or empty leave the parameter untouched, so the usual "missing value"
// error still applies. The input map is not modified.
func (t *Tool) withEnvDefaults(args map[string]any, lookup func(string) (string, bool)) map[string]any {
	var out map[string]any
	for _, p := range t.ToolParameters {
		env := strings.TrimSpace(p.ParamEnv)
		if env == "" || p.ParamName == GlobalsKey || p.ParamName == EnvKey {
			continue
		}
		if v, ok := args[p.ParamName]; ok && strings.TrimSpace(fmt.Sprint(v)) != "" {
			continue
		}
		val, ok := lookup(env)
		if !ok || val == "" {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(args)+1)
			maps.Copy(out, args)
		}
		out[p.ParamName] = val
	}
	if out == nil {
		return args
	}
	return out
}

// GetParsedCommand renders the command template with the user-supplied args
// plus the global settings (under .global). It returns an error, rather than
// running a half-rendered command, if the template is invalid or references a
// value that does not exist.
func (t *Tool) GetParsedCommand(args map[string]any, globals map[string]string) (string, error) {
	return renderTemplate(t.Command, args, globals)
}

func renderTemplate(text string, args map[string]any, globals map[string]string) (string, error) {
	return renderTemplateFuncs(text, args, globals, nil)
}

// renderTemplateFuncs is renderTemplate with extra template functions that
// override the defaults (used to quote SQL for a specific database).
func renderTemplateFuncs(text string, args map[string]any, globals map[string]string, funcs template.FuncMap) (string, error) {
	fm := template.FuncMap{"sh": shellQuote, "sqlq": sqlLiteral, "sqlid": sqlIdent, "jsonq": jsonLiteral}
	maps.Copy(fm, funcs)
	tmpl, err := template.New("command").Funcs(fm).
		Option("missingkey=error").Parse(text)
	if err != nil {
		return "", fmt.Errorf("invalid command template: %w", err)
	}

	data := make(map[string]any, len(args)+1)
	maps.Copy(data, args)
	if globals == nil {
		globals = map[string]string{}
	}
	data[GlobalsKey] = globals  // reserved name: always the global settings
	data[EnvKey] = environMap() // reserved name: always the server environment

	var buf strings.Builder
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("cannot build command: %w", err)
	}
	return buf.String(), nil
}

// environMap returns the server's environment as a map for templates.
func environMap() map[string]string {
	env := os.Environ()
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			m[k] = v
		}
	}
	return m
}

func osLookup(k string) (string, bool) { return os.LookupEnv(k) }
