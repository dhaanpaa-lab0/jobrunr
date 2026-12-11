// Package web renders Job Runner's server-side HTML UI (templ + htmx).
package web

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"sort"
	"strings"
	"time"

	"nexussds.com/jobrunr/app/backend/toolmanager"
	"nexussds.com/jobrunr/app/config"
	"nexussds.com/jobrunr/app/queue"
	"nexussds.com/jobrunr/app/sqlrun"
)

func pageTitle(title string) string {
	if title == "" {
		return config.Brand()
	}
	return title + " · " + config.Brand()
}

func badgeClass(status string) string {
	switch status {
	case queue.StatusScheduled:
		return "bg-warning text-dark"
	case queue.StatusPending:
		return "bg-secondary"
	case queue.StatusRunning:
		return "bg-info"
	case queue.StatusComplete:
		return "bg-success"
	case queue.StatusFailed:
		return "bg-danger"
	}
	return "bg-secondary"
}

// commandSummary shows a job's command; scripts are reduced to their first line.
func commandSummary(job queue.Job) string {
	var lines []string
	for l := range strings.SplitSeq(job.Command, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	switch {
	case len(lines) == 0:
		return ""
	case job.Shell != "" && len(lines) > 1:
		return lines[0] + " …"
	}
	return lines[0]
}

func duration(job queue.Job) string {
	if job.Started == nil {
		return ""
	}
	end := time.Now()
	if job.Finished != nil {
		end = *job.Finished
	}
	secs := end.Sub(*job.Started).Seconds()
	if secs < 60 {
		return fmt.Sprintf("%.1fs", secs)
	}
	return fmt.Sprintf("%dm %ds", int(secs)/60, int(secs)%60)
}

// matchesFilter reports whether a job matches a case-insensitive search term.
func matchesFilter(job queue.Job, term string) bool {
	term = strings.ToLower(strings.TrimSpace(term))
	if term == "" {
		return true
	}
	for _, v := range []string{job.ID, job.Tool, job.Command, job.Status, job.SubmittedBy} {
		if strings.Contains(strings.ToLower(v), term) {
			return true
		}
	}
	return false
}

// ToolOption is an entry in the runner's tool dropdown.
type ToolOption struct{ Key, Title string }

func toolOptions() []ToolOption {
	var opts []ToolOption
	for k, title := range toolmanager.GetToolDecodes() {
		opts = append(opts, ToolOption{Key: k, Title: title})
	}
	sort.Slice(opts, func(i, j int) bool {
		a, b := strings.ToLower(opts[i].Title), strings.ToLower(opts[j].Title)
		if a != b {
			return a < b
		}
		return opts[i].Key < opts[j].Key
	})
	return opts
}

// sortedOptions returns a parameter's dropdown options in a stable order.
func sortedOptions(m map[string]string) []ToolOption {
	opts := make([]ToolOption, 0, len(m))
	for k, v := range m {
		opts = append(opts, ToolOption{Key: k, Title: v})
	}
	sort.Slice(opts, func(i, j int) bool { return opts[i].Title < opts[j].Title })
	return opts
}

// lineHTML is one line of job output as an SSE-swappable fragment.
func lineHTML(line string) string {
	return `<div class="out-line">` + html.EscapeString(strings.TrimRight(line, "\r")) + `</div>`
}

// csvLinksHTML renders download buttons for saved CSV files ("" for none).
func csvLinksHTML(files []string) string {
	if len(files) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(`<div class="mt-2"><span class="me-2">Download CSV:</span>`)
	for _, f := range files {
		sb.WriteString(`<a class="btn btn-sm btn-outline-success me-1" download href="/csv/` + html.EscapeString(url.PathEscape(f)) + `">` + html.EscapeString(f) + `</a>`)
	}
	sb.WriteString(`</div>`)
	return sb.String()
}

func badgeHTML(status string) string {
	return `<span class="badge ` + badgeClass(status) + `">` + html.EscapeString(status) + `</span>`
}

func scriptSummary(script string) string {
	var lines []string
	for l := range strings.SplitSeq(script, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	switch {
	case len(lines) == 0:
		return ""
	case len(lines) == 1:
		return lines[0]
	}
	return fmt.Sprintf("%s … (%d lines)", lines[0], len(lines))
}

func toolFormHeading(f ToolForm) string {
	if f.New {
		return "New tool file"
	}
	return "Edit " + f.Name + ".tool.yaml"
}

// toolFormInit is the JSON state handed to the Alpine toolForm component.
func toolFormInit(f ToolForm) string {
	b, err := json.Marshal(struct {
		Mode   string      `json:"mode"`
		File   string      `json:"file"`
		Params []ParamForm `json:"params"`
	}{f.Mode, f.File, f.Params})
	if err != nil {
		return "{}"
	}
	return string(b)
}

// formFromToolFile converts a stored tool file into its editable form model.
func formFromToolFile(tf toolmanager.ToolFile) ToolForm {
	f := ToolForm{
		Name: tf.Name, Title: tf.Title, Command: tf.Command, Script: tf.Script,
		Shell: tf.Shell, Timeout: tf.Timeout, DisableImmediate: tf.DisableImmediate, SubmitProtected: tf.SubmitProtected(), CSV: tf.CSV, Mode: "command", Params: []ParamForm{},
	}
	has := func(text, file string) bool { return strings.TrimSpace(text) != "" || strings.TrimSpace(file) != "" }
	switch {
	case has(tf.JS, tf.JSFile):
		f.Mode, f.JS, f.File = "js", tf.JS, tf.JSFile
	case has(tf.Mongosh, tf.MongoshFile):
		f.Mode, f.Mongosh, f.File, f.Connection = "mongosh", tf.Mongosh, tf.MongoshFile, tf.Connection
	case has(tf.SQL, tf.SQLFile):
		f.Mode, f.SQL, f.File, f.Connection = "sql", tf.SQL, tf.SQLFile, tf.Connection
	case has(tf.Script, tf.ScriptFile):
		f.Mode, f.File = "script", tf.ScriptFile
	}
	if f.File != "" {
		// The text lives in the file; the editor shows only the reference.
		f.JS, f.SQL, f.Script, f.Mongosh = "", "", "", ""
	} else if f.Mode == "script" {
		f.Script = tf.Script
	}
	f.Before, f.After, f.BeforeFile, f.AfterFile = tf.Before, tf.After, tf.BeforeFile, tf.AfterFile
	for _, e := range []*toolmanager.EventScript{&f.Before, &f.After, &f.BeforeFile, &f.AfterFile} {
		if e.File != "" {
			e.Script = "" // the text lives in the file
		}
	}
	for _, p := range tf.ToolParameters {
		var lines []string
		for _, o := range sortedOptions(p.ParamOptions) {
			lines = append(lines, o.Key+"="+o.Title)
		}
		f.Params = append(f.Params, ParamForm{Name: p.ParamName, Label: p.ParamLabel, Options: strings.Join(lines, "\n"), Type: p.ParamType, Driver: p.ParamDriver})
	}
	return f
}

// parseOptions turns "value=label" lines into a dropdown option map. A line
// without '=' uses the same text as value and label.
func parseOptions(text string) map[string]string {
	opts := map[string]string{}
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) != "" {
			opts[strings.TrimSpace(k)] = strings.TrimSpace(v)
		} else {
			opts[line] = line
		}
	}
	return opts
}

// envPlaceholder hints, without revealing the value, that a blank field falls
// back to a server environment variable.
func envPlaceholder(p toolmanager.ToolParameter) string {
	if env := strings.TrimSpace(p.ParamEnv); env != "" {
		return "defaults to $" + env
	}
	return ""
}

func sslModeOptions() []string {
	return []string{"prefer", "disable", "allow", "require", "verify-ca", "verify-full"}
}

// connectionsFor returns the stored connections a connection parameter offers:
// all of them, or only those of the given driver.
func connectionsFor(conns []queue.Connection, driver string) []queue.Connection {
	if driver == "" {
		return conns
	}
	var out []queue.Connection
	for _, c := range conns {
		if d, _ := sqlrun.NormalizeDriver(c.Driver); d == driver {
			out = append(out, c)
		}
	}
	return out
}

func connAddress(c queue.Connection) string {
	if c.Driver == "duckdb" || c.Driver == "sqlite" {
		return "(embedded)"
	}
	port := c.Port
	if port == 0 {
		port = 5432
		switch c.Driver {
		case "mariadb":
			port = 3306
		case "mongodb":
			port = 27017
		}
	}
	return fmt.Sprintf("%s:%d", c.Host, port)
}

func connUser(c queue.Connection) string {
	if c.Driver == "duckdb" || c.Driver == "sqlite" {
		return ""
	}
	if c.OSAuth {
		return "(OS user)"
	}
	return c.User
}

func driverLabel(d string) string {
	switch d {
	case "mariadb":
		return "MariaDB"
	case "mongodb":
		return "MongoDB"
	case "duckdb":
		return "DuckDB"
	case "sqlite":
		return "SQLite"
	}
	return "PostgreSQL"
}

func passwordPlaceholder(f ConnectionForm) string {
	if f.Editing && f.PasswordSet {
		return "(unchanged)"
	}
	return ""
}
