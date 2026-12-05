package luarun

import (
	"context"
	"strings"
	"testing"
	"time"
)

func run(t *testing.T, script string, in Input, timeout time.Duration) ([]string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var out []string
	err := Run(ctx, script, in, func(l string) { out = append(out, l) })
	return out, err
}

func TestArgsGlobalsAndOutput(t *testing.T) {
	in := Input{Args: map[string]string{"name": "Ann", "n": "3"}, Global: map[string]string{"SITE": "hq"}}
	out, err := run(t, `
for i = 1, tonumber(args.n) do print("hi " .. args.name .. " " .. i) end
printf("%s@%d", global.SITE, 7)
print("a\nb")`, in, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	want := "hi Ann 1|hi Ann 2|hi Ann 3|hq@7|a|b"
	if got := strings.Join(out, "|"); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestSandbox(t *testing.T) {
	for _, s := range []string{`io.open("/etc/passwd")`, `os.execute("id")`, `dofile("x")`, `require("os")`, `load("return 1")()`, `os.getenv("HOME")`} {
		if _, err := run(t, s, Input{}, 5*time.Second); err == nil {
			t.Errorf("%q should fail in the sandbox", s)
		}
	}
}

func TestErrorsAndSyntax(t *testing.T) {
	_, err := run(t, `print("x") error("boom")`, Input{}, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if Check("for do") == nil {
		t.Fatal("syntax error not detected")
	}
	if Check(`print("ok")`) != nil {
		t.Fatal("valid script rejected")
	}
}

func TestTimeoutStopsRunawayScript(t *testing.T) {
	start := time.Now()
	_, err := run(t, `while true do end`, Input{}, 300*time.Millisecond)
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err=%v after %s", err, time.Since(start))
	}
	if _, err := run(t, `sleep(30)`, Input{}, 300*time.Millisecond); err == nil {
		t.Fatal("sleep not interrupted")
	}
}

func TestInputRoundTrip(t *testing.T) {
	e, _ := EncodeInput(Input{Args: map[string]string{"a": "1"}})
	in, err := DecodeInput([]string{"X=1", e})
	if err != nil || in.Args["a"] != "1" {
		t.Fatalf("%v %v", in, err)
	}
	if _, err := DecodeInput(nil); err == nil {
		t.Fatal("missing input accepted")
	}
}
