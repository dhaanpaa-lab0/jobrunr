package toolmanager

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"nexussds.com/jobrunr/app/jsrun"
	"nexussds.com/jobrunr/app/luarun"
	"nexussds.com/jobrunr/app/queue"
)

// EventScript is a script that runs before or after the tool's own script, in
// bash, JavaScript or Lua. It is given the event ("before" or "after"),
// tool_name and job_id (and job_status for "after"), plus the job's parameters,
// the global settings and the server's environment variables. See queue.RunHook.
type EventScript struct {
	Lang   string `yaml:"lang,omitempty" json:"lang,omitempty"` // "bash", "js" or "lua"
	Script string `yaml:"script,omitempty" json:"script,omitempty"`
	// File takes the script from a file relative to the tools folder instead
	// of Script, like the tool's own script_file.
	File string `yaml:"file,omitempty" json:"file,omitempty"`
}

// Empty reports whether no event script is configured.
func (e EventScript) Empty() bool {
	return strings.TrimSpace(e.Script) == "" && strings.TrimSpace(e.File) == ""
}

// check normalises and validates the script. name is "before" or "after".
func (e *EventScript) check(name string) error {
	e.Lang = strings.ToLower(strings.TrimSpace(e.Lang))
	e.File = strings.TrimSpace(e.File)
	e.Script = strings.ReplaceAll(e.Script, "\r\n", "\n")
	if e.Empty() {
		*e = EventScript{}
		return nil
	}
	switch e.Lang {
	case queue.HookBash:
	case queue.HookJS:
		if err := jsrun.Check(e.Script); err != nil {
			return fmt.Errorf("%s script: JavaScript syntax error: %v", name, err)
		}
	case queue.HookLua:
		if err := luarun.Check(e.Script); err != nil {
			return fmt.Errorf("%s script: Lua syntax error: %v", name, err)
		}
	case "":
		return fmt.Errorf("%s script: choose a language (bash, js or lua)", name)
	default:
		return fmt.Errorf("%s script: unknown language %q (use bash, js or lua)", name, e.Lang)
	}
	return nil
}

// validateHooks checks the event scripts of a tool.
func (t *Tool) validateHooks() error {
	if err := t.Before.check("before"); err != nil {
		return errors.Join(ErrInvalidTool, err)
	}
	if err := t.After.check("after"); err != nil {
		return errors.Join(ErrInvalidTool, err)
	}
	if err := t.BeforeFile.check("before_file"); err != nil {
		return errors.Join(ErrInvalidTool, err)
	}
	if err := t.AfterFile.check("after_file"); err != nil {
		return errors.Join(ErrInvalidTool, err)
	}
	return nil
}

// UsesEmbeddedScripts reports whether anything the tool runs is Lua or
// JavaScript, which may use the stored SQLite/DuckDB connections.
func (t *Tool) UsesEmbeddedScripts() bool {
	return t.IsLua() || t.IsJS() ||
		(!t.Before.Empty() && t.Before.Lang != queue.HookBash) ||
		(!t.After.Empty() && t.After.Lang != queue.HookBash) ||
		(!t.BeforeFile.Empty() && t.BeforeFile.Lang != queue.HookBash) ||
		(!t.AfterFile.Empty() && t.AfterFile.Lang != queue.HookBash)
}

// RenderHooks builds the before and after event scripts for a job. extraEnv is
// added to the Lua/JavaScript ones (the stored embedded connections). Like the
// tool's own Lua and JavaScript, the scripts are not templates: values reach
// them as data. Either result is nil when that script is not configured.
func (t *Tool) RenderHooks(args map[string]any, globals map[string]string, extraEnv []string) (before, after *queue.Hook, err error) {
	build, err := t.hookBuilder(args, globals, extraEnv)
	if err != nil {
		return nil, nil, err
	}
	return build(t.Before), build(t.After), nil
}

// RenderBeforeFile builds the script that runs before each CSV file is created
// in the output folder (nil when not configured). See RenderHooks.
func (t *Tool) RenderBeforeFile(args map[string]any, globals map[string]string, extraEnv []string) (*queue.Hook, error) {
	build, err := t.hookBuilder(args, globals, extraEnv)
	if err != nil {
		return nil, err
	}
	return build(t.BeforeFile), nil
}

// RenderAfterFile builds the script that runs after each CSV file is created
// in the output folder (nil when not configured). See RenderHooks.
func (t *Tool) RenderAfterFile(args map[string]any, globals map[string]string, extraEnv []string) (*queue.Hook, error) {
	build, err := t.hookBuilder(args, globals, extraEnv)
	if err != nil {
		return nil, err
	}
	return build(t.AfterFile), nil
}

func (t *Tool) hookBuilder(args map[string]any, globals map[string]string, extraEnv []string) (func(EventScript) *queue.Hook, error) {
	if t.fileErr != nil {
		return nil, t.fileErr
	}
	args = t.withEnvDefaults(args, os.LookupEnv)
	strArgs := make(map[string]string, len(args))
	for k, v := range args {
		strArgs[k] = fmt.Sprint(v)
	}
	if globals == nil {
		globals = map[string]string{}
	}
	return func(e EventScript) *queue.Hook {
		if e.Empty() {
			return nil
		}
		h := &queue.Hook{Lang: e.Lang, Script: e.Script, Args: strArgs, Global: globals}
		if e.Lang != queue.HookBash {
			h.Env = extraEnv
		}
		return h
	}, nil
}
