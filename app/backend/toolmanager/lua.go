package toolmanager

import (
	"fmt"
	"os"
	"strings"

	"nexussds.com/jobrunr/app/luarun"
	"nexussds.com/jobrunr/app/queue"
)

// IsLua reports whether the tool runs an embedded Lua script.
func (t *Tool) IsLua() bool { return strings.TrimSpace(t.Lua) != "" }

// renderLua builds a Lua job. The script is not a template: values reach it
// as data in the `args` and `global` tables, so they can never alter the code.
func (t *Tool) renderLua(args map[string]interface{}, globals map[string]string) (Rendered, error) {
	if t.Command != "" || strings.TrimSpace(t.Script) != "" || t.IsSQL() || t.IsJS() {
		return Rendered{}, fmt.Errorf("tool %q defines a Lua script together with a command, script, SQL or JavaScript; use only one", t.Title)
	}
	timeout, err := t.timeoutDuration()
	if err != nil {
		return Rendered{}, err
	}
	args = t.withEnvDefaults(args, os.LookupEnv)
	in := luarun.Input{Args: make(map[string]string, len(args)), Global: globals}
	for k, v := range args {
		in.Args[k] = fmt.Sprint(v)
	}
	if in.Global == nil {
		in.Global = map[string]string{}
	}
	entry, err := luarun.EncodeInput(in)
	if err != nil {
		return Rendered{}, err
	}
	return Rendered{Command: t.Lua, Shell: queue.ShellLua, Timeout: timeout, Env: []string{entry}}, nil
}
