package toolmanager

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"nexussds.com/jobrunr/app/jsrun"
	"nexussds.com/jobrunr/app/queue"
)

// IsJS reports whether the tool runs an embedded JavaScript.
func (t *Tool) IsJS() bool { return strings.TrimSpace(t.JS) != "" }

// renderJS builds a JavaScript job. The script is not a template: values reach
// it as data in the `args` and `global` objects, so they can never alter the code.
func (t *Tool) renderJS(args map[string]any, globals map[string]string) (Rendered, error) {
	if t.Command != "" || strings.TrimSpace(t.Script) != "" || t.IsSQL() || t.IsMongosh() {
		return Rendered{}, fmt.Errorf("tool %q defines a JavaScript script together with a command, script, SQL or mongosh script; use only one", t.Title)
	}
	timeout, err := t.timeoutDuration()
	if err != nil {
		return Rendered{}, err
	}
	args = t.withEnvDefaults(args, os.LookupEnv)
	in := jsrun.Input{Args: make(map[string]string, len(args)), Global: globals}
	for k, v := range args {
		in.Args[k] = fmt.Sprint(v)
	}
	if in.Global == nil {
		in.Global = map[string]string{}
	}
	entry, err := jsrun.EncodeInput(in)
	if err != nil {
		return Rendered{}, err
	}
	return Rendered{Command: t.JS, Shell: queue.ShellJS, Timeout: timeout, Env: []string{entry}}, nil
}

var errLuaToolRemoved = errors.New("Lua tool support has been removed; migrate this tool to JavaScript (js or js_file)")

// usesRemovedLua reports whether the definition still has the removed lua or
// lua_file fields, so it can be rejected with a migration message.
func (t *Tool) usesRemovedLua() bool {
	return strings.TrimSpace(t.RemovedLua) != "" || strings.TrimSpace(t.RemovedLuaFile) != ""
}
