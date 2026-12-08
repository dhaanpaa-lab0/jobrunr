// Package luarun runs Lua scripts in-process (gopher-lua, pure Go) for "lua"
// tools. Scripts get the job's parameters and the global settings as tables and
// print their output line by line. Only a small, process-free subset of the
// standard library is loaded, so a script cannot touch the host except through
// the helpers below: `fs` (files in the storage folder), `db` (the stored
// SQLite and DuckDB connections), `json` and `http`.
package luarun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"
	"nexussds.com/jobrunr/app/scriptdb"
	"nexussds.com/jobrunr/app/storefs"
)

// InputEnvKey is the job Env entry that carries the script's input as JSON.
const InputEnvKey = "JOBRUNR_LUA_INPUT"

// Input is what a script sees: `args` (the tool parameters) and `global`
// (the global settings), both tables of strings.
type Input struct {
	Args   map[string]string `json:"args"`
	Global map[string]string `json:"global"`
	Env    []string          `json:"-"` // the job's environment; lists the usable database connections
	// Vars become extra string globals (event scripts: event, tool_name, job_id, job_status).
	Vars map[string]string `json:"-"`
}

// EncodeInput returns the job Env entry for in.
func EncodeInput(in Input) (string, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	return InputEnvKey + "=" + string(b), nil
}

// DecodeInput extracts the input from a job's Env.
func DecodeInput(env []string) (Input, error) {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, InputEnvKey+"="); ok {
			var in Input
			return in, json.Unmarshal([]byte(v), &in)
		}
	}
	return Input{}, errors.New("no input for this Lua job")
}

// Check reports a syntax error in script without running it.
func Check(script string) error {
	_, err := parse.Parse(strings.NewReader(script), "script")
	return err
}

func strTable(L *lua.LState, m map[string]string) *lua.LTable {
	t := L.NewTable()
	for k, v := range m {
		t.RawSetString(k, lua.LString(v))
	}
	return t
}

func openLib(L *lua.LState, name string, fn lua.LGFunction) {
	L.Push(L.NewFunction(fn))
	L.Push(lua.LString(name))
	L.Call(1, 0)
}

// Run executes script with the given input. Output goes to emit, one call per
// line. The context cancels a running script (timeout). A script error is
// returned as an error whose text includes the Lua position and message.
func Run(ctx context.Context, script string, in Input, emit func(string)) error {
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer L.Close()
	L.SetContext(ctx)

	openLib(L, lua.BaseLibName, lua.OpenBase)
	openLib(L, lua.TabLibName, lua.OpenTable)
	openLib(L, lua.StringLibName, lua.OpenString)
	openLib(L, lua.MathLibName, lua.OpenMath)
	// Nothing that reads files or loads other code.
	for _, name := range []string{"dofile", "loadfile", "load", "loadstring", "module", "require"} {
		L.SetGlobal(name, lua.LNil)
	}

	out := func(s string) {
		for line := range strings.SplitSeq(strings.TrimSuffix(s, "\n"), "\n") {
			emit(line)
		}
	}
	L.SetGlobal("print", L.NewFunction(func(L *lua.LState) int {
		parts := make([]string, 0, L.GetTop())
		for i := 1; i <= L.GetTop(); i++ {
			parts = append(parts, L.ToStringMeta(L.Get(i)).String())
		}
		out(strings.Join(parts, "\t"))
		return 0
	}))
	// printf(fmt, ...) is print(string.format(fmt, ...)).
	format := L.GetGlobal("string").(*lua.LTable).RawGetString("format")
	L.SetGlobal("printf", L.NewFunction(func(L *lua.LState) int {
		n := L.GetTop()
		L.Push(format)
		for i := 1; i <= n; i++ {
			L.Push(L.Get(i))
		}
		L.Call(n, 1)
		out(L.ToString(-1))
		return 0
	}))
	// sleep(seconds) waits without ignoring the timeout.
	L.SetGlobal("sleep", L.NewFunction(func(L *lua.LState) int {
		d := time.Duration(float64(L.CheckNumber(1)) * float64(time.Second))
		select {
		case <-time.After(d):
		case <-ctx.Done():
			L.RaiseError("%s", ctx.Err())
		}
		return 0
	}))
	// env(name) reads a server environment variable ("" if unset).
	L.SetGlobal("env", L.NewFunction(func(L *lua.LState) int {
		L.Push(lua.LString(os.Getenv(L.CheckString(1))))
		return 1
	}))
	// environ() returns every server environment variable as a table.
	L.SetGlobal("environ", L.NewFunction(func(L *lua.LState) int {
		m := map[string]string{}
		for _, kv := range os.Environ() {
			if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
				m[k] = v
			}
		}
		L.Push(strTable(L, m))
		return 1
	}))
	// A small os: clock and time only.
	osT := L.NewTable()
	osT.RawSetString("time", L.NewFunction(func(L *lua.LState) int {
		L.Push(lua.LNumber(time.Now().Unix()))
		return 1
	}))
	osT.RawSetString("clock", L.NewFunction(func(L *lua.LState) int {
		L.Push(lua.LNumber(float64(time.Now().UnixNano()) / 1e9))
		return 1
	}))
	osT.RawSetString("date", L.NewFunction(func(L *lua.LState) int {
		L.Push(lua.LString(time.Now().Format("2006-01-02 15:04:05")))
		return 1
	}))
	L.SetGlobal("os", osT)

	st, err := storefs.Open()
	if err != nil {
		return err
	}
	defer st.Close()
	sess := scriptdb.NewSession(ctx, in.Env)
	defer sess.Close()
	openFS(L, st)
	openDB(L, sess)
	openJSON(L)
	openHTTP(L, ctx)

	L.SetGlobal("args", strTable(L, in.Args))
	L.SetGlobal("global", strTable(L, in.Global))
	for k, v := range in.Vars {
		L.SetGlobal(k, lua.LString(v))
	}

	fn, err := L.Load(strings.NewReader(script), "script")
	if err != nil {
		return err
	}
	L.Push(fn)
	if err := L.PCall(0, lua.MultRet, nil); err != nil {
		var ae *lua.ApiError
		if errors.As(err, &ae) && ae.Object != nil {
			return fmt.Errorf("%s", ae.Object.String())
		}
		return err
	}
	return nil
}
