package queue

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestEditorsSeededOnceAndPreserved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q.db")
	q, err := Open(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	list, err := q.ListEditors()
	if err != nil || len(list) != 5 {
		t.Fatalf("seeded %d editors, %v", len(list), err)
	}
	want := map[string]string{"nvim-qt": EditorGraphical, "nvim": EditorTerminal, "vim": EditorTerminal, "gvim": EditorGraphical, "code": EditorGraphical}
	for _, e := range list {
		if want[e.ID] != e.Mode || e.Name == "" || e.Command == "" {
			t.Fatalf("bad seeded editor %+v", e)
		}
	}
	if cfg, _ := q.EditorConfig(); cfg.Default != "" {
		t.Fatalf("default = %q, want none", cfg.Default)
	}
	// A deletion and an edit survive a restart.
	if err := q.DeleteEditor("vim"); err != nil {
		t.Fatal(err)
	}
	if _, err := q.SaveEditor(Editor{ID: "code", Name: "VS Code", Command: "code", Args: "--wait -n", Mode: "graphical"}); err != nil {
		t.Fatal(err)
	}
	q.Close()
	q, err = Open(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	list, _ = q.ListEditors()
	if len(list) != 4 {
		t.Fatalf("after restart %d editors, want 4 (vim stays deleted)", len(list))
	}
	if e, _ := q.GetEditor("code"); e.Name != "VS Code" || e.Args != "--wait -n" {
		t.Fatalf("edit lost: %+v", e)
	}
}

func TestEditorValidationAndDefault(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	for _, bad := range []Editor{
		{ID: "", Name: "x", Command: "x", Mode: "graphical"},
		{ID: "a b", Name: "x", Command: "x", Mode: "graphical"},
		{ID: "a", Name: "", Command: "x", Mode: "graphical"},
		{ID: "a", Name: "x", Command: "", Mode: "graphical"},
		{ID: "a", Name: "x", Command: "x", Mode: "hologram"},
	} {
		if _, err := q.SaveEditor(bad); !errors.Is(err, ErrInvalidEditor) {
			t.Errorf("%+v: err = %v, want ErrInvalidEditor", bad, err)
		}
	}
	if e, err := q.SaveEditor(Editor{ID: " mine ", Name: " Mine ", Command: " ed ", Mode: ""}); err != nil || e.ID != "mine" || e.Mode != EditorGraphical {
		t.Fatalf("normalize: %+v, %v", e, err)
	}
	if err := q.SetDefaultEditor("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown default: %v", err)
	}
	if err := q.SetDefaultEditor("mine"); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := q.EditorConfig(); cfg.Default != "mine" {
		t.Fatalf("default = %q", cfg.Default)
	}
	if err := q.DeleteEditor("mine"); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := q.EditorConfig(); cfg.Default != "" {
		t.Fatalf("default not cleared on delete: %q", cfg.Default)
	}
	if err := q.SetTerminalLauncher("xterm -e {script}"); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := q.EditorConfig(); cfg.Terminal != "xterm -e {script}" {
		t.Fatalf("terminal = %q", cfg.Terminal)
	}
	// Editors are not global settings.
	if s, _ := q.ListSettings(); len(s) != 0 {
		t.Fatalf("editors leaked into settings: %+v", s)
	}
}
