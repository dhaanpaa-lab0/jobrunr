package jsrun

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"nexussds.com/jobrunr/app/sqlrun"
	"nexussds.com/jobrunr/app/storefs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func run(t *testing.T, dir, script string) ([]string, error) {
	t.Helper()
	old := storefs.Dir
	storefs.Dir = dir
	defer func() { storefs.Dir = old }()
	var out []string
	err := Run(context.Background(), script, Input{Args: map[string]string{"n": "x"}}, func(l string) { out = append(out, l) })
	return out, err
}

func TestArgsAndOutput(t *testing.T) {
	out, err := run(t, t.TempDir(), `console.log("hi", args.n); print({a:1}); console.log(typeof require, typeof process)`)
	if err != nil || strings.Join(out, "|") != `hi x|{"a":1}|undefined undefined` {
		t.Fatalf("%q %v", out, err)
	}
}

func TestFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	out, err := run(t, dir, `
fs.writeFile("sub/a.txt", "one"); fs.appendFile("sub/a.txt", "+two");
console.log(fs.readFile("sub/a.txt"), fs.exists("sub/a.txt"), fs.list().join(","), fs.list("sub").join(","));
fs.remove("sub"); console.log(fs.exists("sub"))`)
	if err != nil || strings.Join(out, "|") != "one+two true sub/ a.txt|false" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestStorageEscapeBlocked(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "storage")
	os.WriteFile(filepath.Join(base, "secret.txt"), []byte("s"), 0o644)
	os.MkdirAll(dir, 0o755)
	os.Symlink(base, filepath.Join(dir, "link"))
	for _, s := range []string{
		`fs.readFile("../secret.txt")`,
		`fs.writeFile("../evil.txt", "x")`,
		`fs.readFile("link/secret.txt")`,
		`fs.remove(".")`,
	} {
		if _, err := run(t, dir, s); err == nil {
			t.Errorf("%s: expected an error", s)
		}
	}
	if _, err := os.Stat(filepath.Join(base, "evil.txt")); err == nil {
		t.Fatal("escaped the storage folder")
	}
}

func TestErrorsAndTimeout(t *testing.T) {
	if _, err := run(t, t.TempDir(), `throw new Error("boom")`); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if err := Check("for (;"); err == nil {
		t.Fatal("expected syntax error")
	}
	storefs.Dir = t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := Run(ctx, `while(true){}`, Input{}, func(string) {}); err == nil {
		t.Fatal("expected timeout")
	}
}

func TestDB(t *testing.T) {
	sqlrun.DataDir = t.TempDir()
	env, _ := sqlrun.EncodeEmbedded(map[string]sqlrun.EmbeddedConn{"lite": {Driver: "sqlite", Database: "a.db"}})
	storefs.Dir = t.TempDir()
	var out []string
	err := Run(context.Background(), `
db.exec("lite", "CREATE TABLE t(id INTEGER, n TEXT)");
db.exec("lite", "INSERT INTO t VALUES (?, ?), (?, ?)", [1, "x", 2, null]);
const rows = db.query("lite", "SELECT * FROM t WHERE id > ? ORDER BY id", [0]);
console.log(Array.isArray(rows), rows.length, rows[0].n, rows[1].n === null);
console.log(db.exec("lite", "DELETE FROM t"));
try { db.query("other", "select 1") } catch (e) { console.log("err") }`,
		Input{Env: []string{env}}, func(l string) { out = append(out, l) })
	if err != nil || strings.Join(out, "|") != "true 2 x true|2|err" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestHTTPAndJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/bad" {
			w.WriteHeader(404)
		}
		fmt.Fprintf(w, `{"method":%q,"ctype":%q,"token":%q,"body":%q,"list":[1,2,null]}`, r.Method, r.Header.Get("Content-Type"), r.Header.Get("X-Token"), string(b))
	}))
	defer srv.Close()
	out, err := run(t, t.TempDir(), `
const r = http.get("`+srv.URL+`", {headers: {"X-Token": "abc"}});
const d = r.json();
console.log(r.status, r.ok, d.method, d.token, d.list.length, d.list[2]);
const p = http.post("`+srv.URL+`", {name: "x", n: 2});
console.log(p.json().method, p.json().ctype, JSON.parse(p.json().body).name);
console.log(http.post("`+srv.URL+`", "raw text").json().body);
const bad = http.get("`+srv.URL+`/bad"); console.log(bad.status, bad.ok);
try { http.get("file:///etc/passwd") } catch (e) { console.log("caught", String(e).includes("must start with http")) }
try { http.get("`+srv.URL+`").body && JSON.parse("{nope") } catch (e) { console.log("bad json caught") }`)
	if err != nil {
		t.Fatal(err)
	}
	want := "200 true GET abc 3 null|POST application/json x|raw text|404 false|caught true|bad json caught"
	if got := strings.Join(out, "|"); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestEventVarsAndEnviron(t *testing.T) {
	t.Setenv("JOBRUNR_TEST_ENV", "yes")
	var out []string
	in := Input{Global: map[string]string{"SITE": "hq"}, Vars: map[string]string{"event": "after", "tool_name": "T", "job_id": "abc", "job_status": "failed"}}
	err := Run(context.Background(), `console.log(event, tool_name, job_id, job_status, global.SITE, env("JOBRUNR_TEST_ENV"), environ().JOBRUNR_TEST_ENV)`, in, func(l string) { out = append(out, l) })
	if err != nil || strings.Join(out, "|") != "after T abc failed hq yes yes" {
		t.Fatalf("%q %v", out, err)
	}
}
