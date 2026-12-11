package queue

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"nexussds.com/jobrunr/app/sqlrun"
)

// stubMongosh installs a fake mongosh (JOBRUNR_MONGOSH_BIN) that prints how it
// was called and what it was given, then behaves as the script asks.
func stubMongosh(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stub")
	}
	p := filepath.Join(t.TempDir(), "mongosh")
	script := `#!/bin/sh
for a in "$@"; do echo "ARG:$a"; done
while [ $# -gt 0 ]; do [ "$1" = "--file" ] && f="$2"; shift; done
echo "FILE:$f"
echo "FILEMODE:$(ls -l "$f" | cut -c1-10)"
echo "ENV:tag=$tag global=$GLOBAL_KEY pw=[$MONGO_PASSWORD] drv=[$JOBRUNR_DB_DRIVER]"
cat "$f"
echo "to stderr" >&2
case "$(cat "$f")" in
  *fail*) exit 3;;
  *sleep*) sleep 30;;
esac
`
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JOBRUNR_MONGOSH_BIN", p)
}

func mongoEnv(extra ...string) []string {
	c := sqlrun.Conn{Driver: sqlrun.DriverMongoDB, Host: "mdb", Port: 27018, Database: "app", User: "me", Password: "s3cretpw", SSLMode: "require"}
	return append(extra, c.Env()...)
}

func TestExecMongosh(t *testing.T) {
	stubMongosh(t)
	var lines []string
	err := ExecMongosh(context.Background(), "print('hello')", mongoEnv("tag=blue", "GLOBAL_KEY=g1"), func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatal(err)
	}
	out := strings.Join(lines, "\n")
	for _, want := range []string{
		"ARG:mongodb://***@mdb:27018/app?authSource=admin", // the credentials are in the URI but blanked in the output
		"ARG:--quiet", "ARG:--tls", "ARG:--tlsAllowInvalidCertificates", "ARG:--file",
		"ENV:tag=blue global=g1 pw=[] drv=[]", // parameters and globals pass, the connection does not
		"print('hello')", "to stderr",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "s3cretpw") {
		t.Fatalf("password leaked:\n%s", out)
	}
	if !strings.Contains(out, "FILEMODE:-rw-------") {
		t.Errorf("script file not private:\n%s", out)
	}
	for _, l := range lines {
		if f, ok := strings.CutPrefix(l, "FILE:"); ok {
			if _, err := os.Stat(f); !os.IsNotExist(err) {
				t.Errorf("temp script %s not removed (%v)", f, err)
			}
		}
	}
}

func TestExecMongoshErrors(t *testing.T) {
	stubMongosh(t)
	// exit status
	err := ExecMongosh(context.Background(), "fail", mongoEnv(), func(string) {})
	if err == nil || !strings.Contains(err.Error(), "exit status 3") || strings.Contains(err.Error(), "s3cretpw") {
		t.Fatalf("exit error = %v", err)
	}
	// only MongoDB connections
	pg := sqlrun.Conn{Driver: sqlrun.DriverPostgres, Host: "pg", Database: "d", User: "u"}.Env()
	if err := ExecMongosh(context.Background(), "print(1)", pg, func(string) {}); err == nil || !strings.Contains(err.Error(), "can only use MongoDB connections") {
		t.Fatalf("postgres accepted: %v", err)
	}
	if err := ExecMongosh(context.Background(), "print(1)", nil, func(string) {}); err == nil {
		t.Fatal("no connection accepted")
	}
	// missing binary
	t.Setenv("JOBRUNR_MONGOSH_BIN", filepath.Join(t.TempDir(), "no-such-mongosh"))
	if err := ExecMongosh(context.Background(), "print(1)", mongoEnv(), func(string) {}); err == nil || !strings.Contains(err.Error(), "mongosh was not found") {
		t.Fatalf("missing binary: %v", err)
	}
}

func TestMongoshJobStreamsAndTimesOut(t *testing.T) {
	stubMongosh(t)
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	ok, _ := q.Enqueue("T", Spec{Command: "print('hi')", Shell: ShellMongosh, Env: mongoEnv("tag=t1")}, nil)
	j := finished(t, q, ok.ID)
	out := output(t, q, ok.ID)
	if j.Status != StatusComplete || !strings.Contains(out, "print('hi')") || strings.Contains(out, "s3cretpw") {
		t.Fatalf("status %s:\n%s", j.Status, out)
	}
	if pub := j.Public(); len(pub.Env) != 0 {
		t.Fatalf("job env exposed: %v", pub.Env)
	}
	failed, _ := q.Enqueue("T", Spec{Command: "fail", Shell: ShellMongosh, Env: mongoEnv()}, nil)
	if j := finished(t, q, failed.ID); j.Status != StatusFailed {
		t.Fatalf("failing script status %s", j.Status)
	}
	slow, _ := q.Enqueue("T", Spec{Command: "sleep", Shell: ShellMongosh, Env: mongoEnv(), Timeout: time.Second}, nil)
	start := time.Now()
	j = finished(t, q, slow.ID)
	if j.Status != StatusFailed || time.Since(start) > 15*time.Second || !strings.Contains(output(t, q, slow.ID), "timed out") {
		t.Fatalf("timeout: status %s after %s:\n%s", j.Status, time.Since(start), output(t, q, slow.ID))
	}
}
