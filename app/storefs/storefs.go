// Package storefs is the file access that scripts (Lua and JavaScript tools)
// get: reading and writing files inside the storage folder and nowhere else.
// It is built on os.Root, which refuses "..", absolute paths and symlinks that
// lead outside the folder.
package storefs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"nexussds.com/jobrunr/app/persistence"
)

// Dir is the only folder scripts can read from and write to.
var Dir = persistence.SpecialFolders["storage"]

// MaxFileSize caps what ReadFile will load into memory.
const MaxFileSize = 32 << 20

// Store is an open storage folder. Close it when the script ends.
type Store struct{ root *os.Root }

// Open creates the storage folder if needed and opens it.
func Open() (*Store, error) {
	if err := os.MkdirAll(Dir, 0o755); err != nil {
		return nil, fmt.Errorf("storage folder: %w", err)
	}
	r, err := os.OpenRoot(Dir)
	if err != nil {
		return nil, fmt.Errorf("storage folder: %w", err)
	}
	return &Store{root: r}, nil
}

func (s *Store) Close() error { return s.root.Close() }

// rel maps a script path to a path under the root ("/a" and "a" are the same).
func rel(p string) string {
	p = strings.TrimLeft(strings.ReplaceAll(p, "\\", "/"), "/")
	if p = path.Clean(p); p == "" {
		return "."
	}
	return p
}

// Clean turns an error into one that names the script's path, not the host's.
func clean(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s %s: %w", pe.Op, pe.Path, pe.Err)
	}
	return err
}

func (s *Store) ReadFile(p string) (string, error) {
	f, err := s.root.Open(rel(p))
	if err != nil {
		return "", clean(err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return "", clean(err)
	}
	if len(b) > MaxFileSize {
		return "", fmt.Errorf("read %s: file is larger than %d MB", p, MaxFileSize>>20)
	}
	return string(b), nil
}

// WriteFile replaces the file (or appends to it) and creates parent folders.
func (s *Store) WriteFile(p, data string, appendTo bool) error {
	name := rel(p)
	if dir := path.Dir(name); dir != "." {
		if err := s.root.MkdirAll(dir, 0o755); err != nil {
			return clean(err)
		}
	}
	flag := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if appendTo {
		flag = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	}
	f, err := s.root.OpenFile(name, flag, 0o644)
	if err != nil {
		return clean(err)
	}
	if _, err := f.WriteString(data); err != nil {
		f.Close()
		return clean(err)
	}
	return clean(f.Close())
}

func (s *Store) Exists(p string) bool {
	_, err := s.root.Stat(rel(p))
	return err == nil
}

// Info describes a file or folder.
type Info struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	IsDir    bool   `json:"isDir"`
	Modified string `json:"modified"`
}

func (s *Store) Stat(p string) (Info, error) {
	st, err := s.root.Stat(rel(p))
	if err != nil {
		return Info{}, clean(err)
	}
	return Info{st.Name(), st.Size(), st.IsDir(), st.ModTime().Format(time.RFC3339)}, nil
}

// List returns the sorted names in a folder; folders end with "/".
func (s *Store) List(dir string) ([]string, error) {
	d, err := s.root.Open(rel(dir))
	if err != nil {
		return nil, clean(err)
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, clean(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() {
			n += "/"
		}
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

func (s *Store) Mkdir(p string) error { return clean(s.root.MkdirAll(rel(p), 0o755)) }

// Remove deletes a file or a folder with its contents, never the root itself.
func (s *Store) Remove(p string) error {
	name := rel(p)
	if name == "." {
		return errors.New("remove: cannot remove the storage folder itself")
	}
	return clean(s.root.RemoveAll(name))
}
