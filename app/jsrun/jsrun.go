// Package jsrun runs JavaScript scripts in-process (goja, pure Go) for "js"
// tools. Scripts get the job's parameters and the global settings as objects
// and print their output line by line. The only ways a script touches the host
// are the `fs` object (files inside the storage folder, see storefs), the
// `db` object (the stored SQLite and DuckDB connections, see scriptdb) and the
// `http` object (GET and POST requests, see httpx).
package jsrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dop251/goja"
	"nexussds.com/jobrunr/app/httpx"
	"nexussds.com/jobrunr/app/scriptdb"
	"nexussds.com/jobrunr/app/storefs"
)

// InputEnvKey is the job Env entry that carries the script's input as JSON.
const InputEnvKey = "JOBRUNR_JS_INPUT"

// Input is what a script sees: `args` (the tool parameters) and `global`
// (the global settings), both objects of strings. Env is the job's
// environment, which lists the database connections the script may use.
type Input struct {
	Args   map[string]string `json:"args"`
	Global map[string]string `json:"global"`
	Env    []string          `json:"-"`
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
	return Input{}, errors.New("no input for this JavaScript job")
}

// Check reports a syntax error in script without running it.
func Check(script string) error {
	_, err := goja.Compile("script", script, false)
	return err
}

// Run executes script with the given input. Output goes to emit, one call per
// line. The context cancels a running script (timeout). A script error is
// returned as an error whose text includes the message and position.
func Run(ctx context.Context, script string, in Input, emit func(string)) error {
	prog, err := goja.Compile("script", script, false)
	if err != nil {
		return err
	}
	st, err := storefs.Open()
	if err != nil {
		return err
	}
	defer st.Close()
	sess := scriptdb.NewSession(ctx, in.Env)
	defer sess.Close()

	vm := goja.New()
	vm.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))
	stop := context.AfterFunc(ctx, func() { vm.Interrupt(ctx.Err()) })
	defer stop()

	// Nothing but what is set up below: no require, no process; the network only through http.
	out := func(s string) {
		for _, line := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
			emit(line)
		}
	}
	printFn := func(call goja.FunctionCall) goja.Value {
		parts := make([]string, len(call.Arguments))
		for i, a := range call.Arguments {
			parts[i] = display(a)
		}
		out(strings.Join(parts, " "))
		return goja.Undefined()
	}
	set := func(o *goja.Object, name string, v interface{}) {
		if err := o.Set(name, v); err != nil {
			panic(err)
		}
	}
	set(vm.GlobalObject(), "print", printFn)
	console := vm.NewObject()
	for _, n := range []string{"log", "info", "warn", "error", "debug"} {
		set(console, n, printFn)
	}
	set(vm.GlobalObject(), "console", console)
	set(vm.GlobalObject(), "sleep", func(seconds float64) {
		select {
		case <-time.After(time.Duration(seconds * float64(time.Second))):
		case <-ctx.Done():
			vm.Interrupt(ctx.Err())
		}
	})
	set(vm.GlobalObject(), "env", func(name string) string { return os.Getenv(name) })
	// environ() returns every server environment variable as an object.
	set(vm.GlobalObject(), "environ", func() map[string]string {
		m := map[string]string{}
		for _, kv := range os.Environ() {
			if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
				m[k] = v
			}
		}
		return m
	})
	for k, v := range in.Vars {
		set(vm.GlobalObject(), k, v)
	}
	set(vm.GlobalObject(), "http", newHTTP(ctx, vm))
	set(vm.GlobalObject(), "args", orEmpty(in.Args))
	set(vm.GlobalObject(), "global", orEmpty(in.Global))
	set(vm.GlobalObject(), "fs", newFS(vm, st))
	set(vm.GlobalObject(), "db", newDB(vm, sess))

	if _, err := vm.RunProgram(prog); err != nil {
		var ex *goja.Exception
		var ie *goja.InterruptedError
		switch {
		case errors.As(err, &ie):
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			return errors.New(ie.Error())
		case errors.As(err, &ex):
			return errors.New(strings.TrimSpace(ex.String()))
		}
		return err
	}
	return nil
}

func orEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// display renders a value the way console.log would: strings as-is, objects
// as JSON.
func display(v goja.Value) string {
	if v == nil || goja.IsUndefined(v) {
		return "undefined"
	}
	if _, ok := v.Export().(string); ok {
		return v.String()
	}
	if o, ok := v.(*goja.Object); ok && o.ClassName() != "Error" {
		if b, err := json.Marshal(v.Export()); err == nil {
			return string(b)
		}
	}
	return v.String()
}

// newFS builds the `fs` object over the storage folder.
func newFS(vm *goja.Runtime, st *storefs.Store) *goja.Object {
	o := vm.NewObject()
	fail := func(err error) { panic(vm.NewGoError(err)) }
	set := func(name string, fn interface{}) {
		if err := o.Set(name, fn); err != nil {
			panic(err)
		}
	}
	check := func(err error) {
		if err != nil {
			fail(err)
		}
	}
	// fs.readFile(path) -> string
	set("readFile", func(p string) string {
		s, err := st.ReadFile(p)
		check(err)
		return s
	})
	// fs.writeFile(path, data) replaces the file (parent folders are created);
	// fs.appendFile(path, data) adds to the end.
	set("writeFile", func(p, data string) { check(st.WriteFile(p, data, false)) })
	set("appendFile", func(p, data string) { check(st.WriteFile(p, data, true)) })
	// fs.exists(path) -> bool
	set("exists", func(p string) bool { return st.Exists(p) })
	// fs.stat(path) -> {name, size, isDir, modified}
	set("stat", func(p string) storefs.Info {
		i, err := st.Stat(p)
		check(err)
		return i
	})
	// fs.list(dir) -> names, folders with a trailing "/". dir defaults to the root.
	set("list", func(call goja.FunctionCall) goja.Value {
		dir := "."
		if len(call.Arguments) > 0 && !goja.IsUndefined(call.Argument(0)) {
			dir = call.Argument(0).String()
		}
		names, err := st.List(dir)
		check(err)
		return vm.ToValue(names)
	})
	// fs.mkdir(dir) creates a folder and its parents.
	set("mkdir", func(p string) { check(st.Mkdir(p)) })
	// fs.remove(path) deletes a file or a folder with its contents.
	set("remove", func(p string) { check(st.Remove(p)) })
	return o
}

// newDB builds the `db` object over the SQLite and DuckDB connections.
func newDB(vm *goja.Runtime, sess *scriptdb.Session) *goja.Object {
	o := vm.NewObject()
	fail := func(err error) { panic(vm.NewGoError(err)) }
	params := func(v goja.Value) []any {
		if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
			return nil
		}
		list, ok := v.Export().([]any)
		if !ok {
			fail(errors.New("query parameters must be an array"))
		}
		for _, p := range list {
			switch p.(type) {
			case nil, bool, int64, float64, string:
			default:
				fail(fmt.Errorf("unsupported query parameter %v: use strings, numbers, booleans or null", p))
			}
		}
		return list
	}
	// db.query(connection, sql, [params]) -> array of row objects
	if err := o.Set("query", func(call goja.FunctionCall) goja.Value {
		rows, err := sess.Query(call.Argument(0).String(), call.Argument(1).String(), params(call.Argument(2)))
		if err != nil {
			fail(err)
		}
		b, err := json.Marshal(rows)
		if err != nil {
			fail(err)
		}
		parse, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("parse"))
		v, err := parse(goja.Undefined(), vm.ToValue(string(b)))
		if err != nil {
			fail(err)
		}
		return v
	}); err != nil {
		panic(err)
	}
	// db.exec(connection, sql, [params]) -> number of rows affected
	if err := o.Set("exec", func(call goja.FunctionCall) goja.Value {
		n, err := sess.Exec(call.Argument(0).String(), call.Argument(1).String(), params(call.Argument(2)))
		if err != nil {
			fail(err)
		}
		return vm.ToValue(n)
	}); err != nil {
		panic(err)
	}
	return o
}

// newHTTP builds the `http` object: http.get(url, opts) and http.post(url,
// body, opts). opts is {headers: {...}, timeout: seconds}. An object body is
// sent as JSON, a string as-is. The result is {status, ok, body, headers,
// json()}; json() parses the body. A network failure throws; a 404 or 500
// does not.
func newHTTP(ctx context.Context, vm *goja.Runtime) *goja.Object {
	o := vm.NewObject()
	fail := func(err error) { panic(vm.NewGoError(err)) }
	do := func(method string, url string, body, opts goja.Value) goja.Value {
		req := httpx.Request{Method: method, URL: url}
		if body != nil && !goja.IsUndefined(body) && !goja.IsNull(body) {
			if s, ok := body.Export().(string); ok {
				req.Body = s
			} else {
				b, err := json.Marshal(body.Export())
				if err != nil {
					fail(fmt.Errorf("http.%s: cannot encode the body as JSON: %w", strings.ToLower(method), err))
				}
				req.Body, req.JSON = string(b), true
			}
		}
		if opts != nil && !goja.IsUndefined(opts) && !goja.IsNull(opts) {
			ob, ok := opts.(*goja.Object)
			if !ok {
				fail(errors.New("http: options must be an object"))
			}
			if h, ok := ob.Get("headers").(*goja.Object); ok {
				req.Headers = map[string]string{}
				for _, k := range h.Keys() {
					req.Headers[k] = h.Get(k).String()
				}
			}
			if t := ob.Get("timeout"); t != nil && !goja.IsUndefined(t) && !goja.IsNull(t) {
				req.Timeout = time.Duration(t.ToFloat() * float64(time.Second))
			}
		}
		resp, err := httpx.Do(ctx, req)
		if err != nil {
			fail(fmt.Errorf("http.%s: %w", strings.ToLower(method), err))
		}
		r := vm.NewObject()
		for k, v := range map[string]interface{}{"status": resp.Status, "ok": resp.OK, "body": resp.Body, "headers": resp.Headers} {
			if err := r.Set(k, v); err != nil {
				panic(err)
			}
		}
		if err := r.Set("json", func() goja.Value {
			parse, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("parse"))
			v, err := parse(goja.Undefined(), vm.ToValue(resp.Body))
			if err != nil {
				fail(errors.New("response is not valid JSON"))
			}
			return v
		}); err != nil {
			panic(err)
		}
		return r
	}
	if err := o.Set("get", func(call goja.FunctionCall) goja.Value {
		return do("GET", call.Argument(0).String(), nil, call.Argument(1))
	}); err != nil {
		panic(err)
	}
	if err := o.Set("post", func(call goja.FunctionCall) goja.Value {
		return do("POST", call.Argument(0).String(), call.Argument(1), call.Argument(2))
	}); err != nil {
		panic(err)
	}
	return o
}
