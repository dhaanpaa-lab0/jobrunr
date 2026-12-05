package queue

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"nexussds.com/jobrunr/app/jsrun"
	"nexussds.com/jobrunr/app/luarun"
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

// HookEvent says which run a hook belongs to. JobStatus is only known for the
// "after" event (the job's final status, complete or failed); it is empty for
// "before".
type HookEvent struct {
	Name      string // "before" or "after"
	ToolName  string
	JobID     string
	JobStatus string
}

var (
	envNameRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	envInvalidRe = regexp.MustCompile(`[^A-Za-z0-9_]`)
)

// vars are the values a hook script is given by name.
func (e HookEvent) vars() map[string]string {
	return map[string]string{"event": e.Name, "tool_name": e.ToolName, "job_id": e.JobID, "job_status": e.JobStatus}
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
// returned, ready to show to the user. A "before" event stops at the first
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
			if ev.Name == "before" {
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
