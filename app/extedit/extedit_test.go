package extedit

import (
	"context"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/spf13/viper"
	"nexussds.com/jobrunr/app/config"
	"nexussds.com/jobrunr/app/persistence"
	"nexussds.com/jobrunr/app/queue"
)

func setPeer(t *testing.T, ip string) {
	old := PeerIP
	PeerIP = func(*fiber.Ctx) net.IP { return net.ParseIP(ip) }
	t.Cleanup(func() { PeerIP = old })
}

func check(t *testing.T, host string, headers map[string]string) bool {
	t.Helper()
	app := fiber.New()
	var ok bool
	app.Get("/", func(c *fiber.Ctx) error { ok = DirectLocalhost(c); return nil })
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = host
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if _, err := app.Test(req); err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestDirectLocalhost(t *testing.T) {
	setPeer(t, "127.0.0.1")
	for _, host := range []string{"localhost", "localhost:8089", "127.0.0.1:8089", "[::1]:8089"} {
		if !check(t, host, nil) {
			t.Errorf("host %q should be allowed", host)
		}
	}
	setPeer(t, "::1")
	if !check(t, "localhost:8089", nil) {
		t.Error("::1 peer should be allowed")
	}
	if check(t, "jobs.example.com", nil) {
		t.Error("non-local Host allowed")
	}
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded", "X-Real-IP"} {
		if check(t, "localhost:8089", map[string]string{h: "1.2.3.4"}) {
			t.Errorf("%s header allowed", h)
		}
	}
	setPeer(t, "192.168.1.20")
	if check(t, "localhost:8089", nil) {
		t.Error("remote peer allowed")
	}
}

func TestDirectLocalhostConfig(t *testing.T) {
	setPeer(t, "127.0.0.1")
	t.Cleanup(func() { viper.Set(config.KeyPublicURL, nil); viper.Set(config.KeyDisableExternalEditor, nil) })
	viper.Set(config.KeyPublicURL, "https://jobs.example.com")
	if check(t, "localhost:8089", nil) {
		t.Error("remote public URL allowed")
	}
	viper.Set(config.KeyPublicURL, "http://localhost:8089")
	if !check(t, "localhost:8089", nil) {
		t.Error("loopback public URL rejected")
	}
	viper.Set(config.KeyDisableExternalEditor, true)
	if check(t, "localhost:8089", nil) {
		t.Error("disable flag ignored")
	}
}

func TestSplitArgs(t *testing.T) {
	got := SplitArgs(`--wait -c "set ft=sh" 'a b'  c`)
	want := []string{"--wait", "-c", "set ft=sh", "a b", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if SplitArgs("  ") != nil {
		t.Fatal("blank should give no args")
	}
}

func TestExtension(t *testing.T) {
	for in, want := range map[string]string{"bash": ".sh", "js": ".js", "SQL": ".sql", "mongosh": ".js", "": ".txt", "../x": ".txt"} {
		if got := Extension(in); got != want {
			t.Errorf("Extension(%q) = %q, want %q", in, got, want)
		}
	}
}

type fakeStore struct {
	editors map[string]queue.Editor
	cfg     queue.EditorSettings
}

func (f fakeStore) GetEditor(id string) (queue.Editor, error) {
	if e, ok := f.editors[id]; ok {
		return e, nil
	}
	return queue.Editor{}, queue.ErrNotFound
}
func (f fakeStore) EditorConfig() (queue.EditorSettings, error) { return f.cfg, nil }

// stubEditor writes a script that appends a line to the file it is given (and
// records the file name), standing in for a real editor.
func stubEditor(t *testing.T, exit int) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stub")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "seen")
	script := "#!/bin/sh\nfor f; do :; done\necho \"$f\" > " + log + "\necho edited >> \"$f\"\nexit " + itoa(exit) + "\n"
	p := filepath.Join(dir, "stub-editor")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p, log
}

func itoa(n int) string { return string(rune('0' + n)) }

func TestLaunchInline(t *testing.T) {
	bin, seen := stubEditor(t, 0)
	store := fakeStore{editors: map[string]queue.Editor{"stub": {ID: "stub", Name: "Stub", Command: bin, Mode: queue.EditorGraphical}}, cfg: queue.EditorSettings{Default: "stub"}}
	res, err := Launch(context.Background(), store, Request{Kind: KindInline, Content: "echo hi\n", Lang: "bash"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "echo hi\nedited\n" || res.Editor != "stub" {
		t.Fatalf("result %+v", res)
	}
	b, _ := os.ReadFile(seen)
	file := strings.TrimSpace(string(b))
	if !strings.HasSuffix(file, ".sh") {
		t.Fatalf("temp file %q has no .sh extension", file)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("temp file %q not removed (%v)", file, err)
	}
	if _, err := os.Stat(filepath.Dir(file)); !os.IsNotExist(err) {
		t.Fatalf("temp dir not removed")
	}
}

func TestLaunchRejections(t *testing.T) {
	bin, _ := stubEditor(t, 0)
	failing, _ := stubEditor(t, 3)
	store := fakeStore{editors: map[string]queue.Editor{
		"stub":    {ID: "stub", Name: "Stub", Command: bin, Mode: queue.EditorGraphical},
		"failing": {ID: "failing", Name: "Failing", Command: failing, Mode: queue.EditorGraphical},
		"missing": {ID: "missing", Name: "Missing", Command: "definitely-not-an-editor-xyz", Mode: queue.EditorGraphical},
	}}
	tools := t.TempDir()
	old := persistence.SpecialFolders["tools"]
	persistence.SpecialFolders["tools"] = tools
	t.Cleanup(func() { persistence.SpecialFolders["tools"] = old })

	for name, req := range map[string]Request{
		"no editor":        {Kind: KindInline},
		"arbitrary editor": {Editor: "/bin/sh", Kind: KindInline},
		"unknown editor":   {Editor: "nope", Kind: KindInline},
		"not on PATH":      {Editor: "missing", Kind: KindInline},
		"editor fails":     {Editor: "failing", Kind: KindInline},
		"bad kind":         {Editor: "stub", Kind: "weird"},
		"traversal":        {Editor: "stub", Kind: KindFile, File: "../secret.sh"},
		"absolute":         {Editor: "stub", Kind: KindFile, File: "/etc/passwd"},
		"definition":       {Editor: "stub", Kind: KindFile, File: "x.tool.yaml"},
	} {
		_, err := Launch(context.Background(), store, req)
		if _, ok := err.(*UserError); !ok {
			t.Errorf("%s: err = %v, want a UserError", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(tools, "..", "secret.sh")); err == nil {
		t.Fatal("traversal created a file")
	}
}

func TestLaunchFileCreatesAndEdits(t *testing.T) {
	bin, _ := stubEditor(t, 0)
	store := fakeStore{editors: map[string]queue.Editor{"stub": {ID: "stub", Name: "Stub", Command: bin, Mode: queue.EditorGraphical}}}
	tools := t.TempDir()
	old := persistence.SpecialFolders["tools"]
	persistence.SpecialFolders["tools"] = tools
	t.Cleanup(func() { persistence.SpecialFolders["tools"] = old })

	if _, err := Launch(context.Background(), store, Request{Editor: "stub", Kind: KindFile, File: "scripts/new.sh"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(tools, "scripts", "new.sh"))
	if err != nil || string(b) != "edited\n" {
		t.Fatalf("file = %q, %v", b, err)
	}
}

func TestLaunchTerminalEditorUsesLauncher(t *testing.T) {
	bin, _ := stubEditor(t, 0)
	// "sh {script}" stands in for a terminal emulator that runs the wrapper.
	store := fakeStore{
		editors: map[string]queue.Editor{"vi": {ID: "vi", Name: "Vi", Command: bin, Mode: queue.EditorTerminal}},
		cfg:     queue.EditorSettings{Terminal: "sh {script}"},
	}
	res, err := Launch(context.Background(), store, Request{Editor: "vi", Kind: KindInline, Content: "select 1;\n", Lang: "sql"})
	if err != nil || res.Content != "select 1;\nedited\n" {
		t.Fatalf("res %+v, err %v", res, err)
	}
	// A failing editor status is reported.
	failing, _ := stubEditor(t, 2)
	store.editors["vi"] = queue.Editor{ID: "vi", Name: "Vi", Command: failing, Mode: queue.EditorTerminal}
	if _, err := Launch(context.Background(), store, Request{Editor: "vi", Kind: KindInline}); err == nil || !strings.Contains(err.Error(), "status 2") {
		t.Fatalf("err = %v", err)
	}
	// An unknown launcher is a user error, not a hang.
	store.cfg.Terminal = "no-such-terminal-xyz {script}"
	if _, err := Launch(context.Background(), store, Request{Editor: "vi", Kind: KindInline}); err == nil {
		t.Fatal("missing launcher accepted")
	}
}
