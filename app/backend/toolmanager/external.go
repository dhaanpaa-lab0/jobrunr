package toolmanager

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"nexussds.com/jobrunr/app/persistence"
)

// maxExternalSize caps an external script file.
const maxExternalSize = 1 << 20

// externalRefs lists, for a tool, each multi-line field with the file field
// that can supply it.
func (t *Tool) externalRefs() []struct {
	field, file *string
	key         string
} {
	return []struct {
		field, file *string
		key         string
	}{
		{&t.Script, &t.ScriptFile, "script_file"},
		{&t.SQL, &t.SQLFile, "sql_file"},
		{&t.JS, &t.JSFile, "js_file"},
		{&t.Mongosh, &t.MongoshFile, "mongosh_file"},
		{&t.Before.Script, &t.Before.File, "before.file"},
		{&t.After.Script, &t.After.File, "after.file"},
		{&t.BeforeFile.Script, &t.BeforeFile.File, "before_file.file"},
		{&t.AfterFile.Script, &t.AfterFile.File, "after_file.file"},
	}
}

// HasExternal reports whether the tool takes any script from a file.
func (t *Tool) HasExternal() bool {
	for _, r := range t.externalRefs() {
		if strings.TrimSpace(*r.file) != "" {
			return true
		}
	}
	return false
}

// cleanExternalRef validates a script file name and returns it cleaned. It
// must be a relative path inside the tools folder (no absolute paths, "..",
// or tool definitions).
func cleanExternalRef(ref string) (string, error) {
	n := strings.ReplaceAll(strings.TrimSpace(ref), "\\", "/")
	if n == "" || strings.HasPrefix(n, "/") || (len(n) > 1 && n[1] == ':') || strings.ContainsRune(n, 0) {
		return "", fmt.Errorf("script file %q must be a relative path inside the tools folder", ref)
	}
	if c := path.Clean(n); c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("script file %q must be inside the tools folder", ref)
	} else {
		n = c
	}
	if strings.HasSuffix(n, toolSuffix) {
		return "", fmt.Errorf("script file %q cannot be a tool definition", ref)
	}
	return n, nil
}

// ResolveExternalFile returns the absolute path of a script file in the tools
// folder, with the same containment rules as reading it when a tool runs.
// With create, a missing file (and its folders) is created empty.
func ResolveExternalFile(ref string, create bool) (string, error) {
	n, err := cleanExternalRef(ref)
	if err != nil {
		return "", err
	}
	dir, err := filepath.Abs(persistence.SpecialFolders["tools"])
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Stat(n)
	if errors.Is(err, os.ErrNotExist) && create {
		if d := path.Dir(n); d != "." {
			if err := root.MkdirAll(d, 0o755); err != nil {
				return "", fmt.Errorf("script file %q: cannot create its folder (%v)", ref, errors.Unwrap(err))
			}
		}
		f, cerr := root.OpenFile(n, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if cerr != nil && !errors.Is(cerr, os.ErrExist) {
			return "", fmt.Errorf("script file %q: cannot create it (%v)", ref, errors.Unwrap(cerr))
		}
		if f != nil {
			f.Close()
		}
		info, err = root.Stat(n)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("script file %q not found in the tools folder", ref)
		}
		return "", fmt.Errorf("script file %q: cannot use it (%v)", ref, errors.Unwrap(err))
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("script file %q is not a regular file", ref)
	}
	return filepath.Join(dir, filepath.FromSlash(n)), nil
}

// readExternal reads a script file named relative to the tools folder.
// Absolute paths, ".." and symlinks leading outside the folder are refused.
func readExternal(ref string) (string, error) {
	n, err := cleanExternalRef(ref)
	if err != nil {
		return "", err
	}
	dir, err := filepath.Abs(persistence.SpecialFolders["tools"])
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := root.Open(n)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("script file %q not found in the tools folder", ref)
		}
		return "", fmt.Errorf("script file %q: cannot read it (%v)", ref, errors.Unwrap(err))
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxExternalSize+1))
	if err != nil {
		return "", fmt.Errorf("script file %q: %w", ref, err)
	}
	if len(b) > maxExternalSize {
		return "", fmt.Errorf("script file %q is larger than %d MB", ref, maxExternalSize>>20)
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("script file %q is empty", ref)
	}
	return s, nil
}

// loadExternal fills the script fields from their files. Setting both an
// inline script and a file is an error, unless the inline text is the file's
// own content (a definition read back from the API and sent again). The
// returned func clears the loaded fields again, so a saved definition keeps
// only the file reference.
func (t *Tool) loadExternal() (restore func(), err error) {
	var loaded []*string
	restore = func() {
		for _, p := range loaded {
			*p = ""
		}
	}
	for _, r := range t.externalRefs() {
		ref := strings.TrimSpace(*r.file)
		*r.file = ref
		if ref == "" {
			continue
		}
		text, err := readExternal(ref)
		if err != nil {
			restore()
			return func() {}, err
		}
		if strings.TrimSpace(*r.field) != "" && strings.ReplaceAll(*r.field, "\r\n", "\n") != text {
			restore()
			return func() {}, fmt.Errorf("use either an inline script or %s, not both", r.key)
		}
		*r.field = text
		loaded = append(loaded, r.field)
	}
	return restore, nil
}

// resolveExternal is loadExternal for reading a tool: the content stays in
// place, and a problem is remembered and reported when the tool is run.
func (t *Tool) resolveExternal() {
	t.fileErr = nil
	if !t.HasExternal() {
		return
	}
	if _, err := t.loadExternal(); err != nil {
		t.fileErr = err
	}
}
