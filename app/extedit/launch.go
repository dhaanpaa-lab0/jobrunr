package extedit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"nexussds.com/jobrunr/app/backend/toolmanager"
	"nexussds.com/jobrunr/app/queue"
)

const (
	// KindInline edits the given text through a temporary file.
	KindInline = "inline"
	// KindFile edits a script file in the tools folder.
	KindFile = "file"

	maxContent  = 1 << 20
	editTimeout = 2 * time.Hour
)

// Store is where the editor configuration lives (the job queue).
type Store interface {
	GetEditor(id string) (queue.Editor, error)
	EditorConfig() (queue.EditorSettings, error)
}

// Request asks for an editor session.
type Request struct {
	Editor  string `json:"editor"`  // editor ID; empty = the default editor
	Kind    string `json:"kind"`    // KindInline or KindFile
	Content string `json:"content"` // inline: the current text
	Lang    string `json:"lang"`    // inline: language hint (bash, sh, js, sql, mongosh)
	File    string `json:"file"`    // file: path inside the tools folder
}

// Result is the outcome of an editor session.
type Result struct {
	Content string `json:"content"` // inline: the edited text
	Editor  string `json:"editor"`
}

// UserError is a problem the caller can act on (422); anything else is a 500.
type UserError struct{ Msg string }

func (e *UserError) Error() string { return e.Msg }

func userf(format string, a ...any) error { return &UserError{fmt.Sprintf(format, a...)} }

// Extension maps a language hint to a temp-file extension, so the editor
// picks the right syntax highlighting. Unknown languages get .txt.
func Extension(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "bash", "sh", "shell", "script", "zsh":
		return ".sh"
	case "js", "javascript", "mongosh":
		return ".js"
	case "sql":
		return ".sql"
	}
	return ".txt"
}

// Launch opens an editor on the request's text or file and returns when the
// editor has been closed. The editor must be one of the configured ones;
// arbitrary commands are never accepted.
func Launch(ctx context.Context, store Store, req Request) (Result, error) {
	cfg, err := store.EditorConfig()
	if err != nil {
		return Result{}, err
	}
	id := strings.TrimSpace(req.Editor)
	if id == "" {
		id = cfg.Default
	}
	if id == "" {
		return Result{}, userf("no editor selected and no default editor is configured")
	}
	ed, err := store.GetEditor(id)
	if err != nil {
		if errors.Is(err, queue.ErrNotFound) {
			return Result{}, userf("editor %q is not configured", id)
		}
		return Result{}, err
	}
	bin, err := exec.LookPath(ed.Command)
	if err != nil {
		return Result{}, userf("%s: the command %q was not found on the server's PATH", ed.Name, ed.Command)
	}

	var res Result
	res.Editor = ed.ID
	ctx, cancel := context.WithTimeout(ctx, editTimeout)
	defer cancel()

	switch req.Kind {
	case KindFile:
		path, err := toolmanager.ResolveExternalFile(req.File, true)
		if err != nil {
			return res, userf("%v", err)
		}
		return res, run(ctx, ed, bin, path, cfg.Terminal)
	case KindInline:
		if len(req.Content) > maxContent {
			return res, userf("the script is larger than %d MB", maxContent>>20)
		}
		dir, err := os.MkdirTemp("", "jobrunr-edit-")
		if err != nil {
			return res, err
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "script"+Extension(req.Lang))
		if err := os.WriteFile(path, []byte(req.Content), 0o600); err != nil {
			return res, err
		}
		if err := run(ctx, ed, bin, path, cfg.Terminal); err != nil {
			return res, err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return res, userf("could not read the edited script back: %v", errors.Unwrap(err))
		}
		if len(b) > maxContent {
			return res, userf("the edited script is larger than %d MB", maxContent>>20)
		}
		res.Content = strings.ReplaceAll(string(b), "\r\n", "\n")
		return res, nil
	}
	return res, userf("kind must be %q or %q", KindInline, KindFile)
}

func run(ctx context.Context, ed queue.Editor, bin, path, terminal string) error {
	args := append(SplitArgs(ed.Args), path)
	if ed.Mode == queue.EditorTerminal {
		return runInTerminal(ctx, ed, bin, args, terminal)
	}
	cmd := exec.CommandContext(ctx, bin, args...) // explicit argv, never a shell string
	var out bytes.Buffer
	lw := &limitWriter{w: &out, n: 4096} // one writer for both, so exec shares a single pipe
	cmd.Stdout, cmd.Stderr = lw, lw
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return userf("%s: timed out or was cancelled", ed.Name)
		}
		msg := strings.TrimSpace(out.String())
		if msg != "" {
			msg = ": " + msg
		}
		return userf("%s exited with an error (%v)%s", ed.Name, err, msg)
	}
	return nil
}

// runInTerminal opens the editor in a terminal window. A small wrapper script
// runs the editor and records its exit status in a file, which is how we know
// when the user is done (terminal launchers often return immediately).
func runInTerminal(ctx context.Context, ed queue.Editor, bin string, args []string, launcher string) error {
	dir, err := os.MkdirTemp("", "jobrunr-term-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	done := filepath.Join(dir, "done")
	script := filepath.Join(dir, "edit"+wrapperExt())
	if err := os.WriteFile(script, []byte(wrapperScript(bin, args, done)), 0o700); err != nil {
		return err
	}
	argv, err := terminalArgv(launcher, script)
	if err != nil {
		return userf("%v", err)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	if err := cmd.Start(); err != nil {
		return userf("could not open a terminal with %q: %v", argv[0], err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			return userf("%s: timed out or was cancelled", ed.Name)
		case err := <-exited:
			exited = nil // a launcher that returns early (open, gnome-terminal) is fine
			if err != nil && !fileExists(done) {
				return userf("the terminal launcher %q failed: %v", argv[0], err)
			}
		case <-tick.C:
			if b, err := os.ReadFile(done); err == nil {
				if st := strings.TrimSpace(string(b)); st != "0" {
					return userf("%s exited with status %s", ed.Name, st)
				}
				return nil
			}
		}
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func wrapperExt() string {
	switch runtime.GOOS {
	case "windows":
		return ".cmd"
	case "darwin":
		return ".command" // Terminal.app runs .command files
	}
	return ".sh"
}

func wrapperScript(bin string, args []string, done string) string {
	if runtime.GOOS == "windows" {
		q := func(s string) string { return `"` + s + `"` }
		parts := []string{q(bin)}
		for _, a := range args {
			parts = append(parts, q(a))
		}
		return "@echo off\r\n" + strings.Join(parts, " ") + "\r\necho %errorlevel% > " + q(done) + "\r\n"
	}
	parts := []string{shQuote(bin)}
	for _, a := range args {
		parts = append(parts, shQuote(a))
	}
	return "#!/bin/sh\n" + strings.Join(parts, " ") + "\nstatus=$?\necho $status > " + shQuote(done+".tmp") +
		" && mv " + shQuote(done+".tmp") + " " + shQuote(done) + "\nexit $status\n"
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// DefaultTerminalLauncher is the launcher used when none is configured. {script}
// stands for the wrapper script that runs the editor.
func DefaultTerminalLauncher() string {
	switch runtime.GOOS {
	case "darwin":
		return "open -a Terminal {script}"
	case "windows":
		return `cmd /c start "" {script}`
	}
	for _, c := range []struct{ bin, args string }{
		{"x-terminal-emulator", "-e {script}"},
		{"gnome-terminal", "-- {script}"},
		{"konsole", "-e {script}"},
		{"alacritty", "-e {script}"},
		{"kitty", "{script}"},
		{"xterm", "-e {script}"},
	} {
		if _, err := exec.LookPath(c.bin); err == nil {
			return c.bin + " " + c.args
		}
	}
	return "xterm -e {script}"
}

func terminalArgv(launcher, script string) ([]string, error) {
	if strings.TrimSpace(launcher) == "" {
		launcher = DefaultTerminalLauncher()
	}
	argv := SplitArgs(launcher)
	if len(argv) == 0 {
		return nil, errors.New("the terminal launcher is empty")
	}
	replaced := false
	for i, a := range argv {
		if strings.Contains(a, "{script}") {
			argv[i], replaced = strings.ReplaceAll(a, "{script}", script), true
		}
	}
	if !replaced {
		argv = append(argv, script)
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return nil, fmt.Errorf("the terminal launcher %q was not found on the server's PATH; set one under Settings > External Editors", argv[0])
	}
	return argv, nil
}

// SplitArgs splits a command line into arguments, honoring single and double
// quotes. It never invokes a shell.
func SplitArgs(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	has := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, has = r, true
		case r == ' ' || r == '\t':
			if has || cur.Len() > 0 {
				out, has = append(out, cur.String()), false
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if has || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// limitWriter keeps the first n bytes written.
type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		m := min(len(p), l.n)
		l.w.Write(p[:m])
		l.n -= m
	}
	return len(p), nil
}
