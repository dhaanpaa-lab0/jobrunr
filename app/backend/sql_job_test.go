package backend

import (
	"os"
	"strings"
	"testing"

	"nexussds.com/jobrunr/app/backend/toolmanager"
	"nexussds.com/jobrunr/app/queue"
	"nexussds.com/jobrunr/app/sqlrun"
)

// Needs JOBRUNR_TEST_PG ("host:port/db/user"); see sqlrun tests.
func TestStreamSQLCommand(t *testing.T) {
	spec := os.Getenv("JOBRUNR_TEST_PG")
	if spec == "" {
		t.Skip("JOBRUNR_TEST_PG not set")
	}
	hp, rest, _ := strings.Cut(spec, "/")
	host, _, _ := strings.Cut(hp, ":")
	db, user, _ := strings.Cut(rest, "/")
	r := toolmanager.Rendered{
		Shell:   queue.ShellSQL,
		Command: "SELECT 42 AS answer",
		Env:     sqlrun.Conn{Host: host, Database: db, User: user}.Env(),
	}
	var lines []string
	if !StreamCommand(r, func(l string) { lines = append(lines, l) }) {
		t.Fatalf("failed: %q", lines)
	}
	if got := strings.Join(lines, "\n"); !strings.Contains(got, "| 42     |") || !strings.Contains(got, "(1 row)") {
		t.Fatalf("got:\n%s", got)
	}
	r.Command = "SELECT nope"
	lines = nil
	if StreamCommand(r, func(l string) { lines = append(lines, l) }) {
		t.Fatal("expected failure")
	}
}
