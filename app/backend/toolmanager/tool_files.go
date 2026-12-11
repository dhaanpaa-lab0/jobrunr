package toolmanager

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	"nexussds.com/jobrunr/app/jsrun"
	"nexussds.com/jobrunr/app/persistence"
	"nexussds.com/jobrunr/app/sqlrun"
)

const toolSuffix = ".tool.yaml"

var (
	ErrInvalidName = errors.New("name must be 1-64 characters: letters, digits, '_' or '-'")
	ErrNotFound    = errors.New("tool file not found")
	ErrExists      = errors.New("tool file already exists")
	ErrInvalidTool = errors.New("invalid tool definition")

	nameRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	paramRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// ToolFile is a tool definition together with its file name (without suffix).
type ToolFile struct {
	Name string `json:"name"`
	Tool
}

func toolPath(name string) (string, error) {
	if !nameRe.MatchString(name) {
		return "", ErrInvalidName
	}
	dir, err := filepath.Abs(persistence.SpecialFolders["tools"])
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name+toolSuffix), nil
}

// ListToolFiles returns every readable tool file, sorted by name.
func ListToolFiles() ([]ToolFile, error) {
	dir, err := filepath.Abs(persistence.SpecialFolders["tools"])
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := []ToolFile{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), toolSuffix) {
			continue
		}
		if tf, err := ReadToolFile(strings.TrimSuffix(e.Name(), toolSuffix)); err == nil {
			out = append(out, *tf)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func ReadToolFile(name string) (*ToolFile, error) {
	p, err := toolPath(name)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	tf := &ToolFile{Name: name}
	if err := yaml.Unmarshal(b, &tf.Tool); err != nil {
		return nil, err
	}
	tf.resolveExternal()
	return tf, nil
}

func validate(t *Tool) error {
	if t.usesRemovedLua() {
		return errors.Join(ErrInvalidTool, errLuaToolRemoved)
	}
	restore, err := t.loadExternal()
	if err != nil {
		return errors.Join(ErrInvalidTool, err)
	}
	defer restore()
	t.Title = strings.TrimSpace(t.Title)
	t.Command = strings.TrimSpace(t.Command)
	t.Script = strings.ReplaceAll(t.Script, "\r\n", "\n")
	t.Shell = strings.TrimSpace(t.Shell)
	t.Timeout = strings.TrimSpace(t.Timeout)
	if t.Title == "" {
		return errors.Join(ErrInvalidTool, errors.New("title is required"))
	}
	t.SQL = strings.ReplaceAll(t.SQL, "\r\n", "\n")
	t.Connection = strings.TrimSpace(t.Connection)
	t.JS = strings.ReplaceAll(t.JS, "\r\n", "\n")
	t.Mongosh = strings.ReplaceAll(t.Mongosh, "\r\n", "\n")
	if !t.IsSQL() || t.IsJS() || t.IsMongosh() {
		t.CSV = false // only meaningful for SQL/MongoDB tools
	}
	hasScript := strings.TrimSpace(t.Script) != ""
	if t.IsMongosh() {
		if t.Command != "" || hasScript || t.IsSQL() || t.IsJS() {
			return errors.Join(ErrInvalidTool, errors.New("a mongosh tool cannot also have a command, script, SQL or JavaScript"))
		}
		if t.Connection == "" {
			return errors.Join(ErrInvalidTool, errors.New("a mongosh tool needs a MongoDB connection (a stored connection name, or {{.param}})"))
		}
		if err := t.checkMongoshConnection(); err != nil {
			return errors.Join(ErrInvalidTool, err)
		}
		t.Script, t.Shell, t.SQL, t.JS = "", "", "", ""
		hasScript = false
	} else if t.IsJS() {
		if t.Command != "" || hasScript || t.IsSQL() {
			return errors.Join(ErrInvalidTool, errors.New("a JavaScript tool cannot also have a command, script or SQL"))
		}
		if err := jsrun.Check(t.JS); err != nil {
			return errors.Join(ErrInvalidTool, errors.New("JavaScript syntax error: "+err.Error()))
		}
		t.Script, t.Shell, t.SQL, t.Connection = "", "", "", ""
		hasScript = false
	} else if t.IsSQL() {
		if t.Command != "" || hasScript {
			return errors.Join(ErrInvalidTool, errors.New("a SQL tool cannot also have a command or a script"))
		}
		if t.Connection == "" {
			return errors.Join(ErrInvalidTool, errors.New("a SQL tool needs a connection (a stored connection name, or {{.param}})"))
		}
		t.Script, t.Shell = "", ""
		hasScript = false
	} else {
		t.SQL, t.Connection = "", "" // only meaningful for SQL tools
		switch {
		case t.Command == "" && !hasScript:
			return errors.Join(ErrInvalidTool, errors.New("a command or a script is required (or choose SQL or JavaScript and enter a script)"))
		case t.Command != "" && hasScript:
			return errors.Join(ErrInvalidTool, errors.New("use either a command or a script, not both"))
		}
	}
	if !t.IsSQL() && !t.IsJS() && !t.IsMongosh() && !hasScript {
		t.Script, t.Shell = "", "" // a shell only applies to scripts
	} else if hasScript && t.Shell != "" && !shellNamePattern.MatchString(t.Shell) {
		return errors.Join(ErrInvalidTool, errors.New("invalid shell: use an interpreter name such as sh or bash"))
	}
	if _, err := t.timeoutDuration(); err != nil {
		return errors.Join(ErrInvalidTool, err)
	}
	if err := t.validateHooks(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range t.ToolParameters {
		p := &t.ToolParameters[i]
		p.ParamName = strings.TrimSpace(p.ParamName)
		if !paramRe.MatchString(p.ParamName) {
			return errors.Join(ErrInvalidTool, errors.New("parameter names must be letters, digits or '_' and not start with a digit"))
		}
		if seen[p.ParamName] {
			return errors.Join(ErrInvalidTool, errors.New("duplicate parameter name: "+p.ParamName))
		}
		seen[p.ParamName] = true
		p.ParamType, p.ParamDriver = strings.TrimSpace(p.ParamType), strings.TrimSpace(p.ParamDriver)
		switch p.ParamType {
		case "":
			if p.ParamDriver != "" {
				return errors.Join(ErrInvalidTool, errors.New("parameter "+p.ParamName+": a driver filter only applies to connection parameters"))
			}
		case ParamTypeConnection:
			if p.ParamDriver != "" {
				d, ok := sqlrun.NormalizeDriver(p.ParamDriver)
				if !ok {
					return errors.Join(ErrInvalidTool, errors.New("parameter "+p.ParamName+": unknown driver "+p.ParamDriver))
				}
				p.ParamDriver = d
			}
			if t.IsMongosh() {
				// A mongosh tool only works with MongoDB: a blank filter becomes mongodb.
				switch p.ParamDriver {
				case "":
					p.ParamDriver = sqlrun.DriverMongoDB
				case sqlrun.DriverMongoDB:
				default:
					return errors.Join(ErrInvalidTool, errors.New("parameter "+p.ParamName+": a mongosh tool can only use MongoDB connections (param_driver must be mongodb)"))
				}
			}
			p.ParamOptions = nil // the connections are the options
		default:
			return errors.Join(ErrInvalidTool, errors.New("parameter "+p.ParamName+": unknown type "+p.ParamType))
		}
		if strings.TrimSpace(p.ParamLabel) == "" {
			p.ParamLabel = p.ParamName
		}
		if p.ParamOptions == nil {
			p.ParamOptions = map[string]string{}
		}
	}
	return nil
}

// WriteToolFile creates or updates a tool file. With create set it fails if the file exists.
func WriteToolFile(name string, t Tool, create bool) error {
	p, err := toolPath(name)
	if err != nil {
		return err
	}
	if err := validate(&t); err != nil {
		return err
	}
	// The submission password is managed separately (SetSubmitPassword): an
	// update keeps whatever is stored, a new file starts without one.
	t.SubmitPasswordHash = ""
	if !create {
		if old, err := ReadToolFile(name); err == nil {
			t.SubmitPasswordHash = old.SubmitPasswordHash
		}
	}
	if t.ToolParameters == nil {
		t.ToolParameters = []ToolParameter{}
	}
	b, err := yaml.Marshal(&t)
	if err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if create {
		flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	} else if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	f, err := os.OpenFile(p, flags, 0644)
	if errors.Is(err, os.ErrExist) {
		return ErrExists
	} else if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func DeleteToolFile(name string) error {
	p, err := toolPath(name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	} else {
		return err
	}
}
