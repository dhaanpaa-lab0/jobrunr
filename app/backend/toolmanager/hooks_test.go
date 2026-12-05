package toolmanager

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"nexussds.com/jobrunr/app/persistence"
	"nexussds.com/jobrunr/app/queue"
)

func TestValidateEventScripts(t *testing.T) {
	good := Tool{Title: "t", Command: "ls", Before: EventScript{Lang: " Lua ", Script: "print(1)"}, After: EventScript{Lang: "bash", Script: "echo hi"}}
	if err := validate(&good); err != nil {
		t.Fatal(err)
	}
	if good.Before.Lang != "lua" {
		t.Fatalf("lang not normalised: %q", good.Before.Lang)
	}
	empty := Tool{Title: "t", Command: "ls", Before: EventScript{Lang: "lua"}}
	if err := validate(&empty); err != nil || !empty.Before.Empty() || empty.Before.Lang != "" {
		t.Fatalf("an empty script should be dropped: %+v %v", empty.Before, err)
	}
	for name, bad := range map[string]Tool{
		"no lang":    {Title: "t", Command: "ls", Before: EventScript{Script: "x"}},
		"bad lang":   {Title: "t", Command: "ls", After: EventScript{Lang: "perl", Script: "x"}},
		"lua syntax": {Title: "t", Command: "ls", Before: EventScript{Lang: "lua", Script: "for do"}},
		"js syntax":  {Title: "t", Command: "ls", After: EventScript{Lang: "js", Script: "function ("}},
	} {
		if err := validate(&bad); !errors.Is(err, ErrInvalidTool) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestEventScriptYAMLRoundTrip(t *testing.T) {
	var tool Tool
	err := yaml.Unmarshal([]byte("title: t\ncommand: ls\nbefore:\n  lang: js\n  script: console.log(1)\nafter:\n  lang: bash\n  file: scripts/after.sh\n"), &tool)
	if err != nil || tool.Before.Lang != "js" || tool.After.File != "scripts/after.sh" {
		t.Fatalf("%+v %v", tool, err)
	}
	out, _ := yaml.Marshal(Tool{Title: "t", Command: "ls"})
	if strings.Contains(string(out), "before") || strings.Contains(string(out), "after") {
		t.Fatalf("unset event scripts should not be written:\n%s", out)
	}
}

func TestRenderHooks(t *testing.T) {
	tool := Tool{Title: "t", Command: "ls",
		Before:         EventScript{Lang: "lua", Script: "print(args.who)"},
		After:          EventScript{Lang: "bash", Script: "echo done"},
		ToolParameters: []ToolParameter{{ParamName: "who"}}}
	before, after, err := tool.RenderHooks(map[string]interface{}{"who": 7}, map[string]string{"SITE": "hq"}, []string{"X=1"})
	if err != nil || before == nil || after == nil {
		t.Fatalf("%v %v %v", before, after, err)
	}
	if before.Lang != queue.HookLua || before.Args["who"] != "7" || before.Global["SITE"] != "hq" || len(before.Env) != 1 {
		t.Fatalf("before = %+v", before)
	}
	if len(after.Env) != 0 {
		t.Fatalf("bash hooks do not get the embedded connection entry: %+v", after)
	}
	none := Tool{Title: "t", Command: "ls"}
	if b, a, err := none.RenderHooks(nil, nil, nil); b != nil || a != nil || err != nil {
		t.Fatalf("%v %v %v", b, a, err)
	}
	if !tool.UsesEmbeddedScripts() || none.UsesEmbeddedScripts() {
		t.Fatal("UsesEmbeddedScripts")
	}
}

func TestGlobalHooksFile(t *testing.T) {
	dir := t.TempDir()
	old := persistence.SpecialFolders["tools"]
	persistence.SpecialFolders["tools"] = dir
	defer func() { persistence.SpecialFolders["tools"] = old }()

	if g, err := ReadGlobalHooks(); err != nil || !g.Before.Empty() || !g.After.Empty() {
		t.Fatalf("missing file should mean no hooks: %+v %v", g, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "after.js"), []byte("console.log(job_status)"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := WriteGlobalHooks(GlobalHooks{Before: EventScript{Lang: "bash", Script: "echo hi"}, After: EventScript{Lang: "js", File: "after.js"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, GlobalHooksFile))
	if strings.Contains(string(raw), "console.log") || !strings.Contains(string(raw), "after.js") {
		t.Fatalf("only the file reference should be saved:\n%s", raw)
	}
	g, err := ReadGlobalHooks()
	if err != nil || g.After.Script != "console.log(job_status)" || g.Before.Lang != "bash" {
		t.Fatalf("%+v %v", g, err)
	}
	before, after, err := g.Render(map[string]interface{}{"a": 1}, map[string]string{"K": "v"}, []string{"E=1"})
	if err != nil || before.Label != "global before" || after.Label != "global after" || len(after.Env) != 1 || len(before.Env) != 0 {
		t.Fatalf("%+v %+v %v", before, after, err)
	}
	if !g.Embedded() {
		t.Fatal("a js script is embedded")
	}

	if err := WriteGlobalHooks(GlobalHooks{Before: EventScript{Lang: "lua", Script: "for do"}}); !errors.Is(err, ErrInvalidTool) {
		t.Fatalf("bad syntax should be refused: %v", err)
	}
	if g2, _ := ReadGlobalHooks(); g2.Before.Lang != "bash" {
		t.Fatal("a refused write must not change the file")
	}
	if err := os.WriteFile(filepath.Join(dir, GlobalHooksFile), []byte("before: {lang: perl, script: x}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadGlobalHooks(); !errors.Is(err, ErrInvalidTool) {
		t.Fatalf("a broken file must be an error: %v", err)
	}
	if err := WriteGlobalHooks(GlobalHooks{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, GlobalHooksFile)); !os.IsNotExist(err) {
		t.Fatal("empty hooks should remove the file")
	}
}
