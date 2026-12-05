package backend

import (
	"os"
	"strings"
	"testing"

	"nexussds.com/jobrunr/app/backend/toolmanager"
)

// stderr must be included, in order with stdout, and '|' / leading spaces in
// the output (psql tables) must come through untouched.
func TestStreamCommandIncludesStderrInOrder(t *testing.T) {
	r := toolmanager.Rendered{
		Shell: "sh",
		Command: "echo ' id | name'\n" +
			"echo 'NOTICE:  something happened' >&2\n" +
			"echo '  1 | alice'\n" +
			"echo 'ERROR:  oops' >&2\n",
	}
	var lines []string
	if !StreamCommand(r, func(l string) { lines = append(lines, l) }) {
		t.Fatalf("command reported failure: %q", lines)
	}
	want := []string{" id | name", "NOTICE:  something happened", "  1 | alice", "ERROR:  oops"}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %q want %q", lines, want)
	}
}

func TestStreamCommandReportsFailureAfterOutput(t *testing.T) {
	var lines []string
	ok := StreamCommand(toolmanager.Rendered{Shell: "sh", Command: "echo boom >&2\nexit 2"}, func(l string) { lines = append(lines, l) })
	if ok || len(lines) != 2 || lines[0] != "boom" || !strings.HasPrefix(lines[1], "Error:") {
		t.Fatalf("ok=%v lines=%q", ok, lines)
	}
}

// Importing persistence creates ./data, ./log, ./tmp, ./tools and tools.txt in
// the package directory; remove the empty leftovers after the tests.
func TestMain(m *testing.M) {
	code := m.Run()
	for _, d := range []string{"data", "log", "tmp", "tools"} {
		_ = os.Remove(d)
	}
	_ = os.Remove("tools.txt")
	os.Exit(code)
}
