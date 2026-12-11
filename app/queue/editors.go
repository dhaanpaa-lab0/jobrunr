package queue

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// External editors live in their own bucket (never in bucketSettings), so they
// are not exposed as {{.global.KEY}} template variables or $GLOBAL_* variables.
//
// Keys: "e:<id>" -> Editor JSON, and "meta" -> editorMeta JSON.

const (
	// EditorGraphical editors open their own window.
	EditorGraphical = "graphical"
	// EditorTerminal editors need a terminal window.
	EditorTerminal = "terminal"

	maxEditorField = 200
)

var (
	editorIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

	// ErrInvalidEditor is returned for an editor that fails validation.
	ErrInvalidEditor = errors.New("invalid editor")
)

// Editor is a local program that can edit a script.
type Editor struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Command string `json:"command"` // executable name or absolute path
	Args    string `json:"args"`    // default CLI arguments, before the file name
	Mode    string `json:"mode"`    // EditorGraphical or EditorTerminal
}

// EditorSettings is the editor-related configuration besides the list itself.
type EditorSettings struct {
	// Default is the editor ID used without asking ("" = prompt each time).
	Default string `json:"default"`
	// Terminal is the terminal launcher for text-mode editors ("" = the OS default).
	Terminal string `json:"terminal"`
}

type editorMeta struct {
	Initialized bool `json:"initialized"`
	EditorSettings
}

var metaKey = []byte("meta")

func editorKey(id string) []byte { return []byte("e:" + id) }

// SeededEditors are added on first start.
func SeededEditors() []Editor {
	return []Editor{
		{ID: "nvim-qt", Name: "Graphical NeoVim", Command: "nvim-qt", Args: "--nofork", Mode: EditorGraphical},
		{ID: "nvim", Name: "Text Mode NeoVim", Command: "nvim", Mode: EditorTerminal},
		{ID: "vim", Name: "Text Mode Vim", Command: "vim", Mode: EditorTerminal},
		{ID: "gvim", Name: "Graphical Vim", Command: "gvim", Args: "--nofork", Mode: EditorGraphical},
		{ID: "code", Name: "Visual Studio Code", Command: "code", Args: "--wait", Mode: EditorGraphical},
	}
}

// seedEditors adds the default editors once. Afterwards edits and deletions
// are preserved, so a deleted editor is never re-added.
func seedEditors(tx *bolt.Tx) error {
	b := tx.Bucket(bucketEditors)
	var meta editorMeta
	if v := b.Get(metaKey); v != nil {
		if err := json.Unmarshal(v, &meta); err == nil && meta.Initialized {
			return nil
		}
	}
	for _, e := range SeededEditors() {
		if b.Get(editorKey(e.ID)) != nil {
			continue
		}
		if err := putEditor(b, e); err != nil {
			return err
		}
	}
	meta.Initialized = true
	return putEditorMeta(b, meta)
}

func putEditor(b *bolt.Bucket, e Editor) error {
	v, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return b.Put(editorKey(e.ID), v)
}

func putEditorMeta(b *bolt.Bucket, m editorMeta) error {
	v, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return b.Put(metaKey, v)
}

func readEditorMeta(b *bolt.Bucket) editorMeta {
	var m editorMeta
	if v := b.Get(metaKey); v != nil {
		_ = json.Unmarshal(v, &m)
	}
	return m
}

// Normalize trims the editor's fields.
func (e Editor) Normalize() Editor {
	e.ID, e.Name = strings.TrimSpace(e.ID), strings.TrimSpace(e.Name)
	e.Command, e.Args = strings.TrimSpace(e.Command), strings.TrimSpace(e.Args)
	e.Mode = strings.ToLower(strings.TrimSpace(e.Mode))
	if e.Mode == "" {
		e.Mode = EditorGraphical
	}
	return e
}

// ValidateEditor checks an editor definition.
func ValidateEditor(e Editor) error {
	switch {
	case !editorIDPattern.MatchString(e.ID):
		return errors.Join(ErrInvalidEditor, errors.New("the ID must be 1-64 characters: letters, digits, '_', '-' or '.'"))
	case e.Name == "" || len(e.Name) > maxEditorField:
		return errors.Join(ErrInvalidEditor, errors.New("the name is required (at most 200 characters)"))
	case e.Command == "" || len(e.Command) > maxEditorField || strings.ContainsRune(e.Command, 0):
		return errors.Join(ErrInvalidEditor, errors.New("the command is required (at most 200 characters)"))
	case len(e.Args) > maxEditorField || strings.ContainsRune(e.Args, 0):
		return errors.Join(ErrInvalidEditor, errors.New("the arguments must be at most 200 characters"))
	case e.Mode != EditorGraphical && e.Mode != EditorTerminal:
		return errors.Join(ErrInvalidEditor, errors.New("the mode must be graphical or terminal"))
	}
	return nil
}

// ListEditors returns the configured editors sorted by name.
func (q *Queue) ListEditors() ([]Editor, error) {
	list := []Editor{}
	err := q.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketEditors).ForEach(func(k, v []byte) error {
			if !strings.HasPrefix(string(k), "e:") {
				return nil
			}
			var e Editor
			if err := json.Unmarshal(v, &e); err == nil {
				list = append(list, e)
			}
			return nil
		})
	})
	sort.Slice(list, func(a, b int) bool {
		if la, lb := strings.ToLower(list[a].Name), strings.ToLower(list[b].Name); la != lb {
			return la < lb
		}
		return list[a].ID < list[b].ID
	})
	return list, err
}

// GetEditor returns one editor, or ErrNotFound.
func (q *Queue) GetEditor(id string) (Editor, error) {
	var e Editor
	err := q.db.View(func(tx *bolt.Tx) error {
		v := tx.Bucket(bucketEditors).Get(editorKey(id))
		if v == nil {
			return ErrNotFound
		}
		return json.Unmarshal(v, &e)
	})
	return e, err
}

// SaveEditor validates and creates or replaces an editor.
func (q *Queue) SaveEditor(e Editor) (Editor, error) {
	e = e.Normalize()
	if err := ValidateEditor(e); err != nil {
		return e, err
	}
	return e, q.db.Update(func(tx *bolt.Tx) error { return putEditor(tx.Bucket(bucketEditors), e) })
}

// DeleteEditor removes an editor (a missing ID is not an error) and clears the
// default if it pointed at it.
func (q *Queue) DeleteEditor(id string) error {
	return q.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketEditors)
		if err := b.Delete(editorKey(id)); err != nil {
			return err
		}
		if m := readEditorMeta(b); m.Default == id {
			m.Default = ""
			return putEditorMeta(b, m)
		}
		return nil
	})
}

// EditorConfig returns the default editor and terminal launcher.
func (q *Queue) EditorConfig() (EditorSettings, error) {
	var s EditorSettings
	err := q.db.View(func(tx *bolt.Tx) error {
		s = readEditorMeta(tx.Bucket(bucketEditors)).EditorSettings
		return nil
	})
	return s, err
}

// SetDefaultEditor selects the default editor; "" clears it.
func (q *Queue) SetDefaultEditor(id string) error {
	return q.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketEditors)
		if id != "" && b.Get(editorKey(id)) == nil {
			return ErrNotFound
		}
		m := readEditorMeta(b)
		m.Initialized, m.Default = true, id
		return putEditorMeta(b, m)
	})
}

// SetTerminalLauncher stores the terminal launcher template ("" = OS default).
func (q *Queue) SetTerminalLauncher(launcher string) error {
	launcher = strings.TrimSpace(launcher)
	if len(launcher) > 400 || strings.ContainsRune(launcher, 0) {
		return errors.Join(ErrInvalidEditor, errors.New("the terminal launcher must be at most 400 characters"))
	}
	return q.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketEditors)
		m := readEditorMeta(b)
		m.Initialized, m.Terminal = true, launcher
		return putEditorMeta(b, m)
	})
}
