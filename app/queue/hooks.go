package queue

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nexussds.com/jobrunr/app/jsrun"
	"nexussds.com/jobrunr/app/luarun"
	"nexussds.com/jobrunr/app/sqlrun"
)

// Languages an event script (a Hook) can be written in.
const (
	HookBash = "bash"
	HookJS   = "js"
	HookLua  = "lua"
)

// Hook is a script that runs before or after a tool's own script. Everything it
// needs is captured when the job is created, so it runs the same way later.
type Hook struct {
	Label  string            `json:"label,omitempty"` // shown in the output, e.g. "global before"; default is the event name
	Lang   string            `json:"lang"`            // bash, js or lua
	Script string            `json:"script"`
	Args   map[string]string `json:"args,omitempty"`   // the job's parameters
	Global map[string]string `json:"global,omitempty"` // the global settings
	Env    []string          `json:"env,omitempty"`    // extra entries; lists the usable database connections
}

// EventBeforeFile is the event that runs before a CSV file is created in the
// output folder.
const EventBeforeFile = "before_file"

// EventAfterFile is the event that runs after a CSV file has been created in
// the output folder.
const EventAfterFile = "after_file"

// HookEvent says which run a hook belongs to. JobStatus is only known for the
// "after" event (the job's final status, complete or failed); it is empty for
// "before".
type HookEvent struct {
	Name      string // "before" or "after"
	ToolName  string
	JobID     string
	JobStatus string

	// Only for the "before_file" event, which runs before each CSV file is
	// created in the output folder.
	FileName string // final name in the output folder
	FilePath string // where the finished data is now (a hidden .part file)
	FileRows int
}

var (
	envNameRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	envInvalidRe = regexp.MustCompile(`[^A-Za-z0-9_]`)
)

// vars are the values a hook script is given by name.
func (e HookEvent) vars() map[string]string {
	v := map[string]string{"event": e.Name, "tool_name": e.ToolName, "job_id": e.JobID, "job_status": e.JobStatus}
	if e.Name == EventBeforeFile || e.Name == EventAfterFile {
		v["file_name"], v["file_path"], v["file_rows"] = e.FileName, e.FilePath, strconv.Itoa(e.FileRows)
	}
	return v
}

// RunHook runs the hook and emits its output line by line. A script error is
// returned.
//
//   - bash: `bash -c`; the server's environment plus event, tool_name, job_id,
//     job_status (empty before), each job parameter by name and each global
//     setting as GLOBAL_<KEY>.
//   - lua / js: the variables above as globals, plus args, global, env(name) and
//     environ(), and the same helpers as a tool script (json, http, fs, db).
func RunHook(ctx context.Context, h Hook, ev HookEvent, emit func(string)) error {
	switch h.Lang {
	case HookLua:
		return luarun.Run(ctx, h.Script, luarun.Input{Args: h.Args, Global: h.Global, Env: h.Env, Vars: ev.vars()}, emit)
	case HookJS:
		return jsrun.Run(ctx, h.Script, jsrun.Input{Args: h.Args, Global: h.Global, Env: h.Env, Vars: ev.vars()}, emit)
	case HookBash:
		var env []string
		for k, v := range h.Args {
			if envNameRe.MatchString(k) {
				env = append(env, k+"="+v)
			}
		}
		for k, v := range h.Global {
			env = append(env, "GLOBAL_"+strings.ToUpper(envInvalidRe.ReplaceAllString(k, "_"))+"="+v)
		}
		sort.Strings(env)
		// Event values last, so a parameter of the same name cannot hide them.
		for k, v := range ev.vars() {
			env = append(env, k+"="+v)
		}
		cmd, err := NewCmd(ctx, h.Script, "bash", env)
		if err != nil {
			return err
		}
		pr, pw := ioPipe()
		cmd.Stdout, cmd.Stderr = pw, pw
		if err := cmd.Start(); err != nil {
			pw.Close()
			pr.Close()
			return err
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			scanLines(pr, emit)
		}()
		waitErr := cmd.Wait()
		pw.Close()
		<-done
		pr.Close()
		return waitErr
	}
	return fmt.Errorf("unknown event script language %q", h.Lang)
}

// RunHookSteps runs hooks for a job in order, each with its own timeout
// (0 = none), prefixing every output line with "[<label>] ". The first error is
// returned, ready to show to the user. A "before" or "before_file" event stops at the first
// failure; an "after" event runs them all, so every script gets to report.
func RunHookSteps(hooks []Hook, ev HookEvent, timeout time.Duration, emit func(string)) error {
	var first error
	for _, h := range hooks {
		label := h.Label
		if label == "" {
			label = ev.Name
		}
		ctx, cancel := context.Background(), context.CancelFunc(func() {})
		if timeout > 0 {
			ctx, cancel = context.WithTimeout(ctx, timeout)
		}
		err := RunHook(ctx, h, ev, func(line string) { emit("[" + label + "] " + line) })
		timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
		cancel()
		switch {
		case timedOut:
			err = fmt.Errorf("%s script timed out after %s and was stopped", label, timeout)
		case err != nil:
			err = fmt.Errorf("%s script failed: %w", label, err)
		}
		if err != nil {
			if ev.Name != "after" && ev.Name != EventAfterFile {
				return err
			}
			if first == nil {
				first = err
			}
			emit("Error: " + err.Error())
		}
	}
	return first
}

// BeforeFileFunc returns the function for sqlrun.CSVOutput.BeforeFile that runs
// the hooks before a CSV file is created, or nil when there are none.
func BeforeFileFunc(hooks []Hook, toolName, jobID string, timeout time.Duration) func(sqlrun.CSVFile, func(string)) error {
	if len(hooks) == 0 {
		return nil
	}
	return func(f sqlrun.CSVFile, emit func(string)) error {
		ev := HookEvent{Name: EventBeforeFile, ToolName: toolName, JobID: jobID, FileName: f.Name, FilePath: f.Path, FileRows: f.Rows}
		return RunHookSteps(hooks, ev, timeout, emit)
	}
}

// AfterFileFunc returns the function for sqlrun.CSVOutput.AfterFile that runs
// the hooks after a CSV file is created, or nil when there are none. A failure
// is written to the job's output; the file stays.
func AfterFileFunc(hooks []Hook, toolName, jobID string, timeout time.Duration) func(sqlrun.CSVFile, func(string)) {
	if len(hooks) == 0 {
		return nil
	}
	return func(f sqlrun.CSVFile, emit func(string)) {
		ev := HookEvent{Name: EventAfterFile, ToolName: toolName, JobID: jobID, FileName: f.Name, FilePath: f.Path, FileRows: f.Rows}
		_ = RunHookSteps(hooks, ev, timeout, emit) // reports its own errors
	}
}
