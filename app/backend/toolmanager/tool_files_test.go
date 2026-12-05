package toolmanager

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nexussds.com/jobrunr/app/persistence"
)

func useTempToolsDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := persistence.SpecialFolders["tools"]
	persistence.SpecialFolders["tools"] = dir
	t.Cleanup(func() { persistence.SpecialFolders["tools"] = old })
	return dir
}

func TestScriptToolFileRoundTrip(t *testing.T) {
	dir := useTempToolsDir(t)
	script := "set -e\nfor i in 1 2; do\n  echo \"$i\"\ndone\n"
	err := WriteToolFile("multi", Tool{Title: "Multi", Script: script, Shell: "bash", Timeout: "30s"}, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "multi.tool.yaml"))
	if !strings.Contains(string(raw), "script: |") || strings.Contains(string(raw), "command:") {
		t.Fatalf("expected a literal block script and no empty command:\n%s", raw)
	}
	tf, err := ReadToolFile("multi")
	if err != nil || tf.Script != script || tf.Shell != "bash" || tf.Timeout != "30s" {
		t.Fatalf("round trip failed: %+v %v", tf, err)
	}
	// the tool loader used by the runner sees it too
	if _, ok := GetTools()["MULTI"]; !ok {
		t.Fatal("script tool not loaded by GetTools")
	}
}

func TestToolFileValidation(t *testing.T) {
	useTempToolsDir(t)
	cases := map[string]Tool{
		"no title":        {Command: "ls"},
		"neither":         {Title: "x"},
		"blank script":    {Title: "x", Script: " \n\t\n"},
		"both":            {Title: "x", Command: "ls", Script: "ls"},
		"bad shell":       {Title: "x", Script: "ls", Shell: "sh; rm"},
		"bad timeout":     {Title: "x", Command: "ls", Timeout: "30"},
		"bad type":        {Title: "x", Command: "ls", ToolParameters: []ToolParameter{{ParamName: "a", ParamType: "nope"}}},
		"bad driver":      {Title: "x", Command: "ls", ToolParameters: []ToolParameter{{ParamName: "a", ParamType: "connection", ParamDriver: "oracle"}}},
		"driver w/o type": {Title: "x", Command: "ls", ToolParameters: []ToolParameter{{ParamName: "a", ParamDriver: "postgres"}}},
	}
	for name, tool := range cases {
		if err := WriteToolFile("v", tool, true); !errors.Is(err, ErrInvalidTool) {
			t.Fatalf("%s: expected ErrInvalidTool, got %v", name, err)
		}
	}
	// a shell on a plain command is dropped rather than saved
	if err := WriteToolFile("plain", Tool{Title: "x", Command: "ls", Shell: "bash"}, true); err != nil {
		t.Fatal(err)
	}
	if tf, _ := ReadToolFile("plain"); tf.Shell != "" {
		t.Fatalf("shell kept on command tool: %q", tf.Shell)
	}
}

// Importing persistence creates ./data, ./log, ./tmp, ./tools and tools.txt in
// the working directory (here, the package directory). Remove the empty
// leftovers so running the tests does not litter the source tree.
func TestMain(m *testing.M) {
	code := m.Run()
	for _, d := range []string{"data", "log", "tmp", "tools"} {
		_ = os.Remove(d) // only succeeds when empty
	}
	_ = os.Remove("tools.txt")
	os.Exit(code)
}
