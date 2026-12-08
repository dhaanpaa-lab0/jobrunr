package sqlrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"nexussds.com/jobrunr/app/persistence"
)

// DataDir is the folder that holds every SQLite and DuckDB database file.
var DataDir = persistence.SpecialFolders["data"]

// memoryDB is the Database value that selects a private in-memory database.
const memoryDB = ":memory:"

// IsEmbedded reports whether the driver is an in-process, file-based database.
func IsEmbedded(driver string) bool { return driver == DriverDuckDB || driver == DriverSQLite }

// ValidateDBName checks the Database of a SQLite/DuckDB connection: ":memory:"
// or a relative file name (subfolders allowed) inside DataDir.
func ValidateDBName(db string) error {
	if db == memoryDB {
		return nil
	}
	if strings.TrimSpace(db) == "" {
		return errors.New("database is required (a file name in the data folder, or :memory:)")
	}
	if strings.ContainsAny(db, "\x00\r\n?#") {
		return errors.New("database name must not contain control characters, '?' or '#'")
	}
	n := strings.ReplaceAll(db, "\\", "/")
	if strings.HasPrefix(n, "/") || filepath.IsAbs(db) || filepath.VolumeName(db) != "" || (len(n) > 1 && n[1] == ':') {
		return fmt.Errorf("database files must live in the %s folder: use a file name such as app.db, not a path", DataDir)
	}
	if c := path.Clean(n); c == "." || c == ".." || strings.HasPrefix(c, "../") || strings.HasSuffix(n, "/") {
		return fmt.Errorf("database files must live in the %s folder: %q is not a valid file name", DataDir, db)
	}
	return nil
}

// DataPath resolves a connection's Database to the file to open, inside
// DataDir (created if needed). ":memory:" is returned unchanged. Symlinks that
// lead out of the folder are refused.
func DataPath(db string) (string, error) {
	if err := ValidateDBName(db); err != nil {
		return "", err
	}
	if db == memoryDB {
		return db, nil
	}
	if err := os.MkdirAll(DataDir, 0o755); err != nil {
		return "", err
	}
	root, err := filepath.Abs(DataDir)
	if err != nil {
		return "", err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return "", err
	}
	p := filepath.Join(root, filepath.FromSlash(path.Clean(strings.ReplaceAll(db, "\\", "/"))))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	check := filepath.Dir(p)
	if _, err := os.Lstat(p); err == nil {
		check = p // the file exists: a symlink must not point out either
	}
	realFilePath, err := filepath.EvalSymlinks(check)
	if err != nil {
		return "", err
	}
	if realFilePath != root && !strings.HasPrefix(realFilePath, root+string(filepath.Separator)) {
		return "", fmt.Errorf("database %q resolves outside the %s folder", db, DataDir)
	}
	return p, nil
}

// EmbeddedConn is a stored SQLite or DuckDB connection as scripts see it.
type EmbeddedConn struct {
	Driver   string `json:"driver"`
	Database string `json:"database"`
}

// EmbeddedEnvKey is the job Env entry that lists the SQLite/DuckDB connections
// a script may use, as a JSON object keyed by connection name.
const EmbeddedEnvKey = "JOBRUNR_SCRIPT_DBS"

// EncodeEmbedded returns the job Env entry for conns.
func EncodeEmbedded(conns map[string]EmbeddedConn) (string, error) {
	b, err := json.Marshal(conns)
	if err != nil {
		return "", err
	}
	return EmbeddedEnvKey + "=" + string(b), nil
}

// DecodeEmbedded extracts the connections from a job's Env (none if absent).
func DecodeEmbedded(env []string) map[string]EmbeddedConn {
	conns := map[string]EmbeddedConn{}
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, EmbeddedEnvKey+"="); ok {
			_ = json.Unmarshal([]byte(v), &conns)
		}
	}
	return conns
}
