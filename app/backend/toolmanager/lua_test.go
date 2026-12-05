package toolmanager

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"nexussds.com/jobrunr/app/queue"
)

func TestRenderLuaEndToEnd(t *testing.T) {
	tool := &Tool{Title: "t", Lua: `print(args.who .. " on " .. global.SITE)`, Timeout: "5s",
		ToolParameters: []ToolParameter{{ParamName: "who"}}}
	r, err := tool.Render(map[string]interface{}{"who": `x"); os.exit() --`}, map[string]string{"SITE": "hq"})
	if err != nil || r.Shell != queue.ShellLua || r.Timeout != 5*time.Second {
		t.Fatalf("%+v %v", r, err)
	}
	var out []string
	err, ok := queue.ExecInProcess(context.Background(), r.Shell, r.Command, r.Env, func(l string) { out = append(out, l) })
	if !ok || err != nil || len(out) != 1 || out[0] != `x"); os.exit() -- on hq` {
		t.Fatalf("ok=%v err=%v out=%q", ok, err, out)
	}
}

func TestValidateLua(t *testing.T) {
	good := Tool{Title: "t", Lua: "print(1)"}
	if err := validate(&good); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]Tool{
		"syntax":   {Title: "t", Lua: "for do"},
		"with cmd": {Title: "t", Lua: "print(1)", Command: "ls"},
		"with sql": {Title: "t", Lua: "print(1)", SQL: "select 1", Connection: "c"},
	} {
		if err := validate(&bad); !errors.Is(err, ErrInvalidTool) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	both := Tool{Title: "t", Lua: "print(1)", Script: "echo"}
	if _, err := both.Render(nil, nil); err == nil || !strings.Contains(err.Error(), "only one") {
		t.Fatalf("err = %v", err)
	}
}
