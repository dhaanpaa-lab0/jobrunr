package toolmanager

import (
	"context"
	"errors"
	"testing"

	"nexussds.com/jobrunr/app/queue"
	"nexussds.com/jobrunr/app/storefs"
)

func TestRenderJSEndToEnd(t *testing.T) {
	storefs.Dir = t.TempDir()
	tool := &Tool{Title: "t", JS: `fs.writeFile("o.txt", args.who); console.log(fs.readFile("o.txt") + " on " + global.SITE)`}
	r, err := tool.Render(map[string]interface{}{"who": `x"); process.exit() //`}, map[string]string{"SITE": "hq"})
	if err != nil || r.Shell != queue.ShellJS {
		t.Fatalf("%+v %v", r, err)
	}
	var out []string
	err, ok := queue.ExecInProcess(context.Background(), r.Shell, r.Command, r.Env, func(l string) { out = append(out, l) })
	if !ok || err != nil || len(out) != 1 || out[0] != `x"); process.exit() // on hq` {
		t.Fatalf("ok=%v err=%v out=%q", ok, err, out)
	}
}

func TestValidateJS(t *testing.T) {
	good := Tool{Title: "t", JS: "console.log(1)"}
	if err := validate(&good); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]Tool{
		"syntax":   {Title: "t", JS: "for ("},
		"with cmd": {Title: "t", JS: "1", Command: "ls"},
		"with lua": {Title: "t", JS: "1", Lua: "print(1)"},
	} {
		if err := validate(&bad); !errors.Is(err, ErrInvalidTool) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
