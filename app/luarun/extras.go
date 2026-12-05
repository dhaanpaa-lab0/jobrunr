package luarun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
	"nexussds.com/jobrunr/app/httpx"
	"nexussds.com/jobrunr/app/scriptdb"
	"nexussds.com/jobrunr/app/storefs"
)

const maxDepth = 64

// ---- JSON ----------------------------------------------------------------

// jsonNull stands for JSON null (a nil cannot be stored in a Lua table).
func newNull(L *lua.LState) *lua.LUserData {
	u := L.NewUserData()
	mt := L.NewTable()
	mt.RawSetString("__tostring", L.NewFunction(func(L *lua.LState) int { L.Push(lua.LString("null")); return 1 }))
	L.SetMetatable(u, mt)
	return u
}

// toGo converts a Lua value to something encoding/json can marshal. A table is
// an array when its keys are exactly 1..n, otherwise an object (an empty
// table is an empty array).
func toGo(v lua.LValue, null lua.LValue, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("value is nested too deeply (or refers to itself)")
	}
	switch t := v.(type) {
	case *lua.LNilType:
		return nil, nil
	case lua.LBool:
		return bool(t), nil
	case lua.LNumber:
		f := float64(t)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, errors.New("cannot encode NaN or infinity")
		}
		return f, nil
	case lua.LString:
		return string(t), nil
	case *lua.LUserData:
		if v == null {
			return nil, nil
		}
	case *lua.LTable:
		n := t.Len()
		count := 0
		t.ForEach(func(lua.LValue, lua.LValue) { count++ })
		if count == n { // keys 1..n, no others
			arr := make([]any, n)
			for i := 1; i <= n; i++ {
				x, err := toGo(t.RawGetInt(i), null, depth+1)
				if err != nil {
					return nil, err
				}
				arr[i-1] = x
			}
			return arr, nil
		}
		obj := make(map[string]any, count)
		var ferr error
		t.ForEach(func(k, val lua.LValue) {
			if ferr != nil {
				return
			}
			var key string
			switch kt := k.(type) {
			case lua.LString:
				key = string(kt)
			case lua.LNumber:
				key = strconv.FormatFloat(float64(kt), 'f', -1, 64)
			default:
				ferr = fmt.Errorf("cannot encode a table key of type %s", k.Type())
				return
			}
			x, err := toGo(val, null, depth+1)
			if err != nil {
				ferr = err
				return
			}
			obj[key] = x
		})
		return obj, ferr
	}
	return nil, fmt.Errorf("cannot encode a %s value", v.Type())
}

// toLua converts decoded JSON (or database values) to Lua. A JSON null becomes
// `null` when it is not nil; in rows (null == nil) it is left out of the table.
func toLua(L *lua.LState, v any, null lua.LValue) lua.LValue {
	switch t := v.(type) {
	case nil:
		if null == nil {
			return lua.LNil
		}
		return null
	case bool:
		return lua.LBool(t)
	case float64:
		return lua.LNumber(t)
	case int64:
		return lua.LNumber(t)
	case string:
		return lua.LString(t)
	case []any:
		tb := L.CreateTable(len(t), 0)
		for _, x := range t {
			tb.Append(toLua(L, x, null))
		}
		return tb
	case map[string]any:
		tb := L.CreateTable(0, len(t))
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if x := toLua(L, t[k], null); x != lua.LNil {
				tb.RawSetString(k, x)
			}
		}
		return tb
	}
	return lua.LString(fmt.Sprint(v))
}

func openJSON(L *lua.LState) {
	null := newNull(L)
	j := L.NewTable()
	j.RawSetString("null", null)
	// json.encode(value [, indent]) -> string
	j.RawSetString("encode", L.NewFunction(func(L *lua.LState) int {
		v, err := toGo(L.CheckAny(1), null, 0)
		if err != nil {
			L.RaiseError("json.encode: %s", err.Error())
		}
		var b []byte
		if indent := L.OptString(2, ""); indent != "" {
			b, err = json.MarshalIndent(v, "", indent)
		} else {
			b, err = json.Marshal(v)
		}
		if err != nil {
			L.RaiseError("json.encode: %s", err.Error())
		}
		L.Push(lua.LString(b))
		return 1
	}))
	// json.decode(text) -> value (JSON null becomes json.null). A parse error
	// is raised; use pcall to handle it.
	j.RawSetString("decode", L.NewFunction(func(L *lua.LState) int {
		dec := json.NewDecoder(bytes.NewReader([]byte(L.CheckString(1))))
		var v any
		if err := dec.Decode(&v); err != nil {
			L.RaiseError("json.decode: %s", err.Error())
		}
		if dec.More() {
			L.RaiseError("json.decode: unexpected data after the value")
		}
		L.Push(toLua(L, v, null))
		return 1
	}))
	L.SetGlobal("json", j)
}

// ---- files ---------------------------------------------------------------

func openFS(L *lua.LState, st *storefs.Store) {
	check := func(err error) {
		if err != nil {
			L.RaiseError("%s", err.Error())
		}
	}
	f := L.NewTable()
	set := func(name string, fn lua.LGFunction) { f.RawSetString(name, L.NewFunction(fn)) }
	// fs.readFile(path) -> string
	set("readFile", func(L *lua.LState) int {
		s, err := st.ReadFile(L.CheckString(1))
		check(err)
		L.Push(lua.LString(s))
		return 1
	})
	// fs.writeFile(path, data) replaces the file (parent folders are created);
	// fs.appendFile(path, data) adds to the end.
	set("writeFile", func(L *lua.LState) int {
		check(st.WriteFile(L.CheckString(1), L.CheckString(2), false))
		return 0
	})
	set("appendFile", func(L *lua.LState) int {
		check(st.WriteFile(L.CheckString(1), L.CheckString(2), true))
		return 0
	})
	// fs.exists(path) -> bool
	set("exists", func(L *lua.LState) int {
		L.Push(lua.LBool(st.Exists(L.CheckString(1))))
		return 1
	})
	// fs.stat(path) -> {name, size, isDir, modified}
	set("stat", func(L *lua.LState) int {
		i, err := st.Stat(L.CheckString(1))
		check(err)
		t := L.NewTable()
		t.RawSetString("name", lua.LString(i.Name))
		t.RawSetString("size", lua.LNumber(i.Size))
		t.RawSetString("isDir", lua.LBool(i.IsDir))
		t.RawSetString("modified", lua.LString(i.Modified))
		L.Push(t)
		return 1
	})
	// fs.list([dir]) -> array of names, folders with a trailing "/"
	set("list", func(L *lua.LState) int {
		names, err := st.List(L.OptString(1, "."))
		check(err)
		t := L.CreateTable(len(names), 0)
		for _, n := range names {
			t.Append(lua.LString(n))
		}
		L.Push(t)
		return 1
	})
	set("mkdir", func(L *lua.LState) int { check(st.Mkdir(L.CheckString(1))); return 0 })
	// fs.remove(path) deletes a file or a folder with its contents.
	set("remove", func(L *lua.LState) int { check(st.Remove(L.CheckString(1))); return 0 })
	L.SetGlobal("fs", f)
}

// ---- databases -----------------------------------------------------------

func openDB(L *lua.LState, sess *scriptdb.Session) {
	params := func(i int) []any {
		if L.GetTop() < i || L.Get(i) == lua.LNil {
			return nil
		}
		t := L.CheckTable(i)
		n := t.Len()
		out := make([]any, n)
		for k := 1; k <= n; k++ {
			switch v := t.RawGetInt(k).(type) {
			case *lua.LNilType, *lua.LUserData: // json.null
				out[k-1] = nil
			case lua.LBool:
				out[k-1] = bool(v)
			case lua.LString:
				out[k-1] = string(v)
			case lua.LNumber:
				f := float64(v)
				if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
					out[k-1] = int64(f)
				} else {
					out[k-1] = f
				}
			default:
				L.RaiseError("query parameter %d must be a string, number, boolean or nil", k)
			}
		}
		return out
	}
	d := L.NewTable()
	// db.query(connection, sql [, params]) -> array of row tables. A NULL column
	// is absent from its row table.
	d.RawSetString("query", L.NewFunction(func(L *lua.LState) int {
		rows, err := sess.Query(L.CheckString(1), L.CheckString(2), params(3))
		if err != nil {
			L.RaiseError("%s", err.Error())
		}
		out := L.CreateTable(len(rows), 0)
		for _, r := range rows {
			rt := L.CreateTable(0, len(r))
			for k, v := range r {
				if lv := toLua(L, v, nil); lv != lua.LNil {
					rt.RawSetString(k, lv)
				}
			}
			out.Append(rt)
		}
		L.Push(out)
		return 1
	}))
	// db.exec(connection, sql [, params]) -> number of rows affected
	d.RawSetString("exec", L.NewFunction(func(L *lua.LState) int {
		n, err := sess.Exec(L.CheckString(1), L.CheckString(2), params(3))
		if err != nil {
			L.RaiseError("%s", err.Error())
		}
		L.Push(lua.LNumber(n))
		return 1
	}))
	L.SetGlobal("db", d)
}

// ---- HTTP ----------------------------------------------------------------

// openHTTP adds http.get(url [, opts]) and http.post(url, body [, opts]).
// opts is a table: headers = {Name = "value"}, timeout = seconds. A table body
// is sent as JSON; a string body as-is. The result is a table with status,
// ok (2xx), body, headers (lower-case names) and json() which decodes the body.
// Network failures raise an error (use pcall); a 404 or 500 does not.
func openHTTP(L *lua.LState, ctx context.Context) {
	// Share json.null so a decoded null compares equal to it (openJSON runs first).
	null := L.GetGlobal("json").(*lua.LTable).RawGetString("null")
	call := func(L *lua.LState, method, url string, body lua.LValue, opts lua.LValue) int {
		req := httpx.Request{Method: method, URL: url}
		switch b := body.(type) {
		case nil, *lua.LNilType:
		case lua.LString:
			req.Body = string(b)
		case *lua.LTable:
			v, err := toGo(b, null, 0)
			if err != nil {
				L.RaiseError("http.%s: %s", strings.ToLower(method), err.Error())
			}
			enc, err := json.Marshal(v)
			if err != nil {
				L.RaiseError("http.%s: %s", strings.ToLower(method), err.Error())
			}
			req.Body, req.JSON = string(enc), true
		default:
			req.Body = body.String()
		}
		if o, ok := opts.(*lua.LTable); ok {
			if h, ok := o.RawGetString("headers").(*lua.LTable); ok {
				req.Headers = map[string]string{}
				h.ForEach(func(k, v lua.LValue) { req.Headers[k.String()] = v.String() })
			}
			if n, ok := o.RawGetString("timeout").(lua.LNumber); ok {
				req.Timeout = time.Duration(float64(n) * float64(time.Second))
			}
		} else if opts != nil && opts != lua.LNil {
			L.ArgError(3, "options must be a table")
		}
		resp, err := httpx.Do(ctx, req)
		if err != nil {
			L.RaiseError("http.%s: %s", strings.ToLower(method), err.Error())
		}
		t := L.NewTable()
		t.RawSetString("status", lua.LNumber(resp.Status))
		t.RawSetString("ok", lua.LBool(resp.OK))
		t.RawSetString("body", lua.LString(resp.Body))
		t.RawSetString("headers", strTable(L, resp.Headers))
		// resp.json() and resp:json() both work.
		t.RawSetString("json", L.NewFunction(func(L *lua.LState) int {
			var v any
			dec := json.NewDecoder(strings.NewReader(resp.Body))
			if err := dec.Decode(&v); err != nil || dec.More() {
				if err == nil {
					err = errors.New("unexpected data after the value")
				}
				L.RaiseError("response is not valid JSON: %s", err.Error())
			}
			L.Push(toLua(L, v, null))
			return 1
		}))
		L.Push(t)
		return 1
	}
	h := L.NewTable()
	h.RawSetString("get", L.NewFunction(func(L *lua.LState) int {
		return call(L, "GET", L.CheckString(1), nil, L.Get(2))
	}))
	h.RawSetString("post", L.NewFunction(func(L *lua.LState) int {
		return call(L, "POST", L.CheckString(1), L.Get(2), L.Get(3))
	}))
	L.SetGlobal("http", h)
}
