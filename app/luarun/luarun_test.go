package luarun

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nexussds.com/jobrunr/app/sqlrun"
	"nexussds.com/jobrunr/app/storefs"
)

func run(t *testing.T, script string, in Input, timeout time.Duration) ([]string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var out []string
	err := Run(ctx, script, in, func(l string) { out = append(out, l) })
	return out, err
}

func TestArgsGlobalsAndOutput(t *testing.T) {
	in := Input{Args: map[string]string{"name": "Ann", "n": "3"}, Global: map[string]string{"SITE": "hq"}}
	out, err := run(t, `
for i = 1, tonumber(args.n) do print("hi " .. args.name .. " " .. i) end
printf("%s@%d", global.SITE, 7)
print("a\nb")`, in, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	want := "hi Ann 1|hi Ann 2|hi Ann 3|hq@7|a|b"
	if got := strings.Join(out, "|"); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestSandbox(t *testing.T) {
	for _, s := range []string{`io.open("/etc/passwd")`, `os.execute("id")`, `dofile("x")`, `require("os")`, `load("return 1")()`, `os.getenv("HOME")`} {
		if _, err := run(t, s, Input{}, 5*time.Second); err == nil {
			t.Errorf("%q should fail in the sandbox", s)
		}
	}
}

func TestErrorsAndSyntax(t *testing.T) {
	_, err := run(t, `print("x") error("boom")`, Input{}, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if Check("for do") == nil {
		t.Fatal("syntax error not detected")
	}
	if Check(`print("ok")`) != nil {
		t.Fatal("valid script rejected")
	}
}

func TestTimeoutStopsRunawayScript(t *testing.T) {
	start := time.Now()
	_, err := run(t, `while true do end`, Input{}, 300*time.Millisecond)
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err=%v after %s", err, time.Since(start))
	}
	if _, err := run(t, `sleep(30)`, Input{}, 300*time.Millisecond); err == nil {
		t.Fatal("sleep not interrupted")
	}
}

func TestInputRoundTrip(t *testing.T) {
	e, _ := EncodeInput(Input{Args: map[string]string{"a": "1"}})
	in, err := DecodeInput([]string{"X=1", e})
	if err != nil || in.Args["a"] != "1" {
		t.Fatalf("%v %v", in, err)
	}
	if _, err := DecodeInput(nil); err == nil {
		t.Fatal("missing input accepted")
	}
}

func runLua(t *testing.T, script string, env []string) ([]string, error) {
	t.Helper()
	storefs.Dir = t.TempDir()
	sqlrun.DataDir = t.TempDir()
	var out []string
	err := Run(context.Background(), script, Input{Env: env}, func(l string) { out = append(out, l) })
	return out, err
}

func TestLuaFiles(t *testing.T) {
	out, err := runLua(t, `
fs.writeFile("d/a.txt", "one"); fs.appendFile("d/a.txt", "+two")
print(fs.readFile("d/a.txt"), fs.exists("d/a.txt"), table.concat(fs.list(), ","), fs.stat("d/a.txt").size)
fs.remove("d"); print(fs.exists("d"))
print(pcall(fs.readFile, "../x"))`, nil)
	if err != nil || len(out) != 3 || out[0] != "one+two\ttrue\td/\t7" || out[1] != "false" || !strings.HasPrefix(out[2], "false\t") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestLuaJSON(t *testing.T) {
	out, err := runLua(t, `
print(json.encode({a=1, b={1,2,3}, c="x", d=true}))
print(json.encode({}), json.encode(json.null), json.encode({1,"a",{k=2.5}}))
local v = json.decode('{"n":5,"l":[1,2],"s":"q","z":null,"o":{"k":false}}')
print(v.n, #v.l, v.s, v.z == json.null, v.o.k)
print(pcall(json.decode, "{bad"))`, nil)
	if err != nil || len(out) != 4 ||
		out[0] != `{"a":1,"b":[1,2,3],"c":"x","d":true}` ||
		out[1] != "[]\tnull\t"+`[1,"a",{"k":2.5}]` ||
		out[2] != "5\t2\tq\ttrue\tfalse" || !strings.HasPrefix(out[3], "false\t") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestLuaDB(t *testing.T) {
	env, _ := sqlrun.EncodeEmbedded(map[string]sqlrun.EmbeddedConn{"duck": {Driver: "duckdb", Database: "a.duckdb"}})
	out, err := runLua(t, `
db.exec("duck", "CREATE TABLE t(id INTEGER, n VARCHAR)")
print(db.exec("duck", "INSERT INTO t VALUES (?, ?), (?, ?)", {1, "x", 2, json.null}))
local rows = db.query("duck", "SELECT * FROM t ORDER BY id")
print(#rows, rows[1].n, rows[2].n, rows[2].id)
print(db.exec("duck", "DELETE FROM t WHERE id = ?", {1}))
print(pcall(db.query, "nope", "select 1"))`, []string{env})
	if err != nil || len(out) != 4 || out[0] != "2" || out[1] != "2\tx\tnil\t2" || out[2] != "1" || !strings.HasPrefix(out[3], "false\t") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestHTTPAndJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/bad" {
			w.WriteHeader(404)
		}
		fmt.Fprintf(w, `{"method":%q,"ctype":%q,"token":%q,"body":%q,"list":[1,2,null]}`, r.Method, r.Header.Get("Content-Type"), r.Header.Get("X-Token"), string(b))
	}))
	defer srv.Close()
	out, err := run(t, `
local r = http.get("`+srv.URL+`", {headers = {["X-Token"] = "abc"}})
local d = r.json()
print(r.status, r.ok, d.method, d.token, #d.list, d.list[3] == json.null, r.headers["content-type"])
local p = http.post("`+srv.URL+`", {name = "x", n = 2})
local pd = p:json()
print(pd.method, pd.ctype, json.decode(pd.body).name)
print(http.post("`+srv.URL+`", "raw text").json().body)
local bad = http.get("`+srv.URL+`/bad")
print(bad.status, bad.ok)
print(pcall(http.get, "file:///etc/passwd"))
print(pcall(function() return http.get("`+srv.URL+`").json, json.decode("{nope") end))`, Input{}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(out, "\n")
	for _, w := range []string{"200\ttrue\tGET\tabc\t3\ttrue\tapplication/json", "POST\tapplication/json\tx", "raw text", "404\tfalse", "false\t", "must start with http"} {
		if !strings.Contains(got, w) {
			t.Errorf("output missing %q:\n%s", w, got)
		}
	}
}

func TestEventVarsAndEnviron(t *testing.T) {
	t.Setenv("JOBRUNR_TEST_ENV", "yes")
	out, err := run(t, `print(event, tool_name, job_id, job_status, global.SITE, env("JOBRUNR_TEST_ENV"), environ().JOBRUNR_TEST_ENV)`,
		Input{Global: map[string]string{"SITE": "hq"}, Vars: map[string]string{"event": "after", "tool_name": "T", "job_id": "abc", "job_status": "failed"}}, 5*time.Second)
	if err != nil || strings.Join(out, "|") != "after\tT\tabc\tfailed\thq\tyes\tyes" {
		t.Fatalf("%q %v", out, err)
	}
}
