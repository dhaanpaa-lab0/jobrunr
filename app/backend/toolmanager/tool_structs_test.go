package toolmanager

import (
	"testing"
	"time"
)

func TestGetParsedCommand(t *testing.T) {
	tool := &Tool{Command: "ping -c {{.count}} {{.global.SERVER_IP}}"}

	got, err := tool.GetParsedCommand(map[string]interface{}{"count": "2"}, map[string]string{"SERVER_IP": "10.0.0.1"})
	if err != nil || got != "ping -c 2 10.0.0.1" {
		t.Fatalf("got %q, %v", got, err)
	}

	// missing global and missing arg must fail rather than run a bad command
	if _, err := tool.GetParsedCommand(map[string]interface{}{"count": "2"}, nil); err == nil {
		t.Fatal("expected error for missing global")
	}
	if _, err := tool.GetParsedCommand(nil, map[string]string{"SERVER_IP": "x"}); err == nil {
		t.Fatal("expected error for missing arg")
	}

	// user args cannot shadow the reserved "global" name
	got, err = tool.GetParsedCommand(map[string]interface{}{"count": "1", "global": "evil"}, map[string]string{"SERVER_IP": "good"})
	if err != nil || got != "ping -c 1 good" {
		t.Fatalf("got %q, %v", got, err)
	}

	if _, err := (&Tool{Command: "ping {{"}).GetParsedCommand(nil, nil); err == nil {
		t.Fatal("expected error for invalid template")
	}
}

func TestRenderScript(t *testing.T) {
	tool := &Tool{Title: "s", Shell: "bash", Script: "echo {{.name | sh}}\necho \"$name\" $GLOBAL_SITE_NAME\n"}
	r, err := tool.Render(map[string]interface{}{"name": "it's; rm -rf /", "bad-name": "x"}, map[string]string{"site.name": "HQ"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Shell != "bash" {
		t.Fatalf("shell %q", r.Shell)
	}
	if want := "echo 'it'\\''s; rm -rf /'\necho \"$name\" $GLOBAL_SITE_NAME\n"; r.Command != want {
		t.Fatalf("command %q", r.Command)
	}
	env := map[string]bool{}
	for _, e := range r.Env {
		env[e] = true
	}
	if !env["name=it's; rm -rf /"] || !env["GLOBAL_SITE_NAME=HQ"] || len(r.Env) != 2 {
		t.Fatalf("env %q", r.Env)
	}
}

func TestRenderValidation(t *testing.T) {
	if r, err := (&Tool{Script: "echo hi"}).Render(nil, nil); err != nil || r.Shell != DefaultShell {
		t.Fatalf("default shell: %+v %v", r, err)
	}
	if r, _ := (&Tool{Command: "ls -l"}).Render(nil, nil); r.Shell != "" || len(r.Env) != 0 {
		t.Fatalf("plain command should have no shell/env: %+v", r)
	}
	for name, tool := range map[string]*Tool{
		"both":     {Command: "a", Script: "b"},
		"neither":  {},
		"badshell": {Script: "x", Shell: "sh; rm"},
	} {
		if _, err := tool.Render(nil, nil); err == nil {
			t.Fatalf("%s: expected error", name)
		}
	}
}

func TestRenderTimeout(t *testing.T) {
	r, err := (&Tool{Command: "ls", Timeout: "90s"}).Render(nil, nil)
	if err != nil || r.Timeout != 90*time.Second {
		t.Fatalf("%+v %v", r, err)
	}
	if r, _ := (&Tool{Command: "ls"}).Render(nil, nil); r.Timeout != 0 {
		t.Fatal("no timeout expected")
	}
	for _, bad := range []string{"soon", "-5s", "0s", "30"} {
		if _, err := (&Tool{Command: "ls", Timeout: bad}).Render(nil, nil); err == nil {
			t.Fatalf("timeout %q should be rejected", bad)
		}
	}
}

func TestRenderEnvParameter(t *testing.T) {
	t.Setenv("JOBRUNR_TEST_HOST", "env-host")
	t.Setenv("JOBRUNR_TEST_EMPTY", "")
	tool := &Tool{
		Title:   "e",
		Command: "ping {{.host}}",
		ToolParameters: []ToolParameter{
			{ParamName: "host", ParamEnv: "JOBRUNR_TEST_HOST"},
		},
	}

	for name, args := range map[string]map[string]interface{}{
		"missing": {},
		"blank":   {"host": "  "},
	} {
		r, err := tool.Render(args, nil)
		if err != nil || r.Command != "ping env-host" {
			t.Fatalf("%s: got %q, %v", name, r.Command, err)
		}
	}

	// an explicit value wins, and the caller's map is untouched
	args := map[string]interface{}{"host": "typed"}
	if r, err := tool.Render(args, nil); err != nil || r.Command != "ping typed" {
		t.Fatalf("got %q, %v", r.Command, err)
	}
	blank := map[string]interface{}{"host": ""}
	_, _ = tool.Render(blank, nil)
	if blank["host"] != "" {
		t.Fatal("args mutated")
	}

	// unset or empty variable: still an error, not a half-rendered command
	tool.ToolParameters[0].ParamEnv = "JOBRUNR_TEST_EMPTY"
	if _, err := tool.Render(nil, nil); err == nil {
		t.Fatal("expected error for empty env var")
	}
	tool.ToolParameters[0].ParamEnv = "JOBRUNR_TEST_UNSET_XYZ"
	if _, err := tool.Render(nil, nil); err == nil {
		t.Fatal("expected error for unset env var")
	}
}

func TestTemplateEnv(t *testing.T) {
	t.Setenv("JOBRUNR_TEST_API", "api.example")
	tool := &Tool{Title: "e", Command: "curl {{.env.JOBRUNR_TEST_API}}/{{.path}}"}
	r, err := tool.Render(map[string]interface{}{"path": "x", "env": "evil"}, nil)
	if err != nil || r.Command != "curl api.example/x" {
		t.Fatalf("got %q, %v", r.Command, err)
	}
	if _, err := (&Tool{Title: "e", Command: "{{.env.JOBRUNR_TEST_UNSET_XYZ}}"}).Render(nil, nil); err == nil {
		t.Fatal("expected error for unset variable")
	}
}
