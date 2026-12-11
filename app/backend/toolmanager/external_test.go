package toolmanager

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nexussds.com/jobrunr/app/queue"
)

func TestExternalScriptFiles(t *testing.T) {
	dir := useTempToolsDir(t)
	os.MkdirAll(filepath.Join(dir, "scripts"), 0o755)
	os.WriteFile(filepath.Join(dir, "scripts", "hi.sh"), []byte("echo one\r\necho two\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "scripts", "q.sql"), []byte("SELECT 1 AS a;\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "scripts", "t.js"), []byte("console.log(args.x)\n"), 0o644)

	// A definition written by hand references the file; the file is read on use.
	os.WriteFile(filepath.Join(dir, "sh.tool.yaml"), []byte("title: Sh\nscript_file: scripts/hi.sh\nshell: bash\n"), 0o644)
	tool := GetTool("sh")
	if tool == nil || tool.Script != "echo one\necho two\n" {
		t.Fatalf("tool = %+v", tool)
	}
	r, err := tool.Render(nil, nil)
	if err != nil || r.Shell != "bash" || !strings.Contains(r.Command, "echo two") {
		t.Fatalf("%+v %v", r, err)
	}
	// Editing the file takes effect without touching the definition.
	os.WriteFile(filepath.Join(dir, "scripts", "hi.sh"), []byte("echo changed\n"), 0o644)
	if r, _ := GetTool("sh").Render(nil, nil); !strings.Contains(r.Command, "changed") {
		t.Fatalf("edit not picked up: %q", r.Command)
	}

	// Saving keeps the reference, not the content.
	if err := WriteToolFile("js", Tool{Title: "J", JSFile: "scripts/t.js"}, true); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "js.tool.yaml"))
	if !strings.Contains(string(raw), "js_file: scripts/t.js") || strings.Contains(string(raw), "console.log") {
		t.Fatalf("yaml:\n%s", raw)
	}
	// A definition read back from the API (content and file) can be saved again.
	tf, _ := ReadToolFile("js")
	if tf.JS == "" {
		t.Fatal("content not resolved")
	}
	if err := WriteToolFile("js", tf.Tool, false); err != nil {
		t.Fatal(err)
	}

	// js and sql run end to end from their files.
	r, err = GetTool("js").Render(map[string]any{"x": "hey"}, nil)
	var out []string
	if err == nil {
		err, _ = queue.ExecInProcess(context.Background(), r.Shell, r.Command, r.Env, func(l string) { out = append(out, l) })
	}
	if err != nil || len(out) != 1 || out[0] != "hey" {
		t.Fatalf("%q %v", out, err)
	}
	if err := WriteToolFile("sql", Tool{Title: "S", SQLFile: "scripts/q.sql", Connection: "c"}, true); err != nil {
		t.Fatal(err)
	}
}

func TestExternalScriptFileErrors(t *testing.T) {
	dir := useTempToolsDir(t)
	outside := filepath.Join(filepath.Dir(dir), "secret.sh")
	os.WriteFile(outside, []byte("echo secret"), 0o644)
	os.WriteFile(filepath.Join(dir, "bad.js"), []byte("for ("), 0o644)
	os.WriteFile(filepath.Join(dir, "empty.sh"), []byte("  \n"), 0o644)
	os.Symlink(outside, filepath.Join(dir, "link.sh"))
	for name, tool := range map[string]Tool{
		"missing":     {Title: "t", ScriptFile: "nope.sh"},
		"dotdot":      {Title: "t", ScriptFile: "../secret.sh"},
		"absolute":    {Title: "t", ScriptFile: outside},
		"symlink out": {Title: "t", ScriptFile: "link.sh"},
		"empty":       {Title: "t", ScriptFile: "empty.sh"},
		"syntax":      {Title: "t", JSFile: "bad.js"},
		"both":        {Title: "t", Script: "echo x", ScriptFile: "empty.sh"},
		"two files":   {Title: "t", ScriptFile: "empty.sh", JSFile: "bad.js"},
		"tool yaml":   {Title: "t", ScriptFile: "x.tool.yaml"},
	} {
		if err := validate(&tool); !errors.Is(err, ErrInvalidTool) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// Definitions that still use the removed Lua fields get a migration message.
	for name, tool := range map[string]Tool{
		"lua":      {Title: "t", RemovedLua: "print(1)"},
		"lua_file": {Title: "t", RemovedLuaFile: "x.lua"},
	} {
		if err := validate(&tool); !errors.Is(err, ErrInvalidTool) || !strings.Contains(err.Error(), "JavaScript") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	os.WriteFile(filepath.Join(dir, "old.tool.yaml"), []byte("title: Old\nlua: print(1)\n"), 0o644)
	if _, err := GetTool("old").Render(nil, nil); err == nil || !strings.Contains(err.Error(), "Lua tool support has been removed") {
		t.Fatalf("err = %v", err)
	}
	// A broken reference in a hand-written file is reported when the tool runs.
	os.WriteFile(filepath.Join(dir, "x.tool.yaml"), []byte("title: X\nscript_file: gone.sh\n"), 0o644)
	if _, err := GetTool("x").Render(nil, nil); err == nil || !strings.Contains(err.Error(), "gone.sh") {
		t.Fatalf("err = %v", err)
	}
}
