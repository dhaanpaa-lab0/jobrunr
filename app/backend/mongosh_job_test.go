package backend

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"nexussds.com/jobrunr/app/backend/toolmanager"
	"nexussds.com/jobrunr/app/queue"
	"nexussds.com/jobrunr/app/sqlrun"
)

// Immediate runs go through streamCommand; mongosh is replaced by a stub.
func TestStreamMongoshCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub")
	}
	stub := filepath.Join(t.TempDir(), "mongosh")
	script := "#!/bin/sh\nwhile [ $# -gt 0 ]; do [ \"$1\" = \"--file\" ] && f=\"$2\"; shift; done\ncat \"$f\"\necho \"tag=$tag\"\ngrep -q fail \"$f\" && exit 2\ngrep -q sleep \"$f\" && sleep 30\nexit 0\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JOBRUNR_MONGOSH_BIN", stub)
	env := append([]string{"tag=blue"}, sqlrun.Conn{Driver: sqlrun.DriverMongoDB, Host: "h", Database: "d", User: "u", Password: "topsecret"}.Env()...)
	r := toolmanager.Rendered{Shell: queue.ShellMongosh, Command: "print(1)\n", Env: env}

	var lines []string
	if !StreamCommand(r, func(l string) { lines = append(lines, l) }) {
		t.Fatalf("failed: %q", lines)
	}
	if got := strings.Join(lines, "\n"); got != "print(1)\ntag=blue" {
		t.Fatalf("got %q", got)
	}
	r.Command, lines = "fail", nil
	if StreamCommand(r, func(l string) { lines = append(lines, l) }) || !strings.Contains(strings.Join(lines, "\n"), "mongosh failed") {
		t.Fatalf("failure not reported: %q", lines)
	}
	r.Command, r.Timeout, lines = "sleep", time.Second, nil
	start := time.Now()
	if StreamCommand(r, func(l string) { lines = append(lines, l) }) || time.Since(start) > 15*time.Second || !strings.Contains(strings.Join(lines, "\n"), "timed out") {
		t.Fatalf("timeout not enforced: %q after %s", lines, time.Since(start))
	}
	t.Setenv("JOBRUNR_MONGOSH_BIN", filepath.Join(t.TempDir(), "missing"))
	r.Command, r.Timeout, lines = "print(1)", 0, nil
	if StreamCommand(r, func(l string) { lines = append(lines, l) }) || !strings.Contains(strings.Join(lines, "\n"), "mongosh was not found") {
		t.Fatalf("missing binary: %q", lines)
	}
}
