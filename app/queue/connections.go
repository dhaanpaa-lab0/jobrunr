package queue

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"

	bolt "go.etcd.io/bbolt"
	"nexussds.com/jobrunr/app/sqlrun"
)

var (
	bucketConnections = []byte("connections") // name -> Connection JSON

	connNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	sslModes        = map[string]bool{"": true, "disable": true, "allow": true, "prefer": true, "require": true, "verify-ca": true, "verify-full": true}

	ErrInvalidConnName = errors.New("name must be 1-64 characters: letters, digits, '_', '-' or '.'")
	ErrInvalidConn     = errors.New("invalid connection")
	ErrConnNotFound    = errors.New("connection not found")
)

// Connection is a stored PostgreSQL or MariaDB connection used by SQL tools. The password
// is encrypted at rest (see secrets.go) and is never returned
// by the API or shown in the UI; see Public.
type Connection struct {
	Name     string `json:"name"`
	Driver   string `json:"driver,omitempty"` // "postgres" (default), "mariadb" or "mongodb"
	Host     string `json:"host"`
	Port     int    `json:"port,omitempty"` // 0 = the driver's default (5432 / 3306 / 27017)
	Database string `json:"database"`
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
	SSLMode  string `json:"sslmode,omitempty"`
	// AuthSource is the MongoDB database that holds the user (default "admin").
	AuthSource string `json:"auth_source,omitempty"`
	// OSAuth logs in as the OS user the server runs as, without a password
	// (PostgreSQL peer auth, MariaDB unix_socket auth). An empty Host (or a
	// socket path) then means the local Unix socket.
	OSAuth bool `json:"os_auth,omitempty"`
}

// Public returns a copy without the password and with HasPassword-style
// information dropped; clients only learn whether one is set via PasswordSet.
func (c Connection) Public() PublicConnection {
	return PublicConnection{Name: c.Name, Driver: c.Driver, Host: c.Host, Port: c.Port, Database: c.Database,
		User: c.User, SSLMode: c.SSLMode, AuthSource: c.AuthSource, OSAuth: c.OSAuth, PasswordSet: c.Password != ""}
}

// PublicConnection is a Connection that is safe to show to API/UI clients.
type PublicConnection struct {
	Name        string `json:"name"`
	Driver      string `json:"driver,omitempty"`
	Host        string `json:"host"`
	Port        int    `json:"port,omitempty"`
	Database    string `json:"database"`
	User        string `json:"user"`
	SSLMode     string `json:"sslmode,omitempty"`
	AuthSource  string `json:"auth_source,omitempty"`
	OSAuth      bool   `json:"os_auth,omitempty"`
	PasswordSet bool   `json:"password_set"`
}

// ValidateConnName checks a connection name.
func ValidateConnName(name string) error {
	if !connNamePattern.MatchString(name) {
		return ErrInvalidConnName
	}
	return nil
}

func (c *Connection) normalize() error {
	c.Name = strings.TrimSpace(c.Name)
	c.Host = strings.TrimSpace(c.Host)
	c.Database = strings.TrimSpace(c.Database)
	c.User = strings.TrimSpace(c.User)
	c.SSLMode = strings.TrimSpace(c.SSLMode)
	if err := ValidateConnName(c.Name); err != nil {
		return err
	}
	fail := func(msg string) error { return errors.Join(ErrInvalidConn, errors.New(msg)) }
	driver, ok := sqlrun.NormalizeDriver(strings.TrimSpace(c.Driver))
	if !ok {
		return fail("driver must be postgres, mariadb, mongodb, sqlite or duckdb")
	}
	c.Driver = driver
	if sqlrun.IsEmbedded(driver) {
		// Embedded: only the database file (in the data folder) or :memory: applies.
		if err := sqlrun.ValidateDBName(c.Database); err != nil {
			return fail(err.Error())
		}
		c.Host, c.User, c.Password, c.SSLMode, c.AuthSource = "", "", "", "", ""
		c.Port, c.OSAuth = 0, false
		return nil
	}
	c.AuthSource = strings.TrimSpace(c.AuthSource)
	if driver != sqlrun.DriverMongoDB {
		c.AuthSource = ""
	}
	if c.OSAuth && driver == sqlrun.DriverMongoDB {
		return fail("OS-user login is not available for MongoDB")
	}
	if c.OSAuth {
		c.User, c.Password = "", "" // the OS user is resolved when the job runs
	}
	switch {
	case c.Host == "" && !c.OSAuth:
		return fail("host is required")
	case c.Database == "":
		return fail("database is required")
	case c.User == "" && !c.OSAuth && driver != sqlrun.DriverMongoDB: // MongoDB may run without auth
		return fail("user is required")
	case c.Port < 0 || c.Port > 65535:
		return fail("port must be between 1 and 65535")
	case !sslModes[c.SSLMode]:
		return fail("sslmode must be disable, allow, prefer, require, verify-ca or verify-full")
	}
	for _, v := range []string{c.Host, c.Database, c.User, c.Password} {
		if strings.ContainsRune(v, 0) || strings.ContainsAny(v, "\r\n") {
			return fail("values must not contain control characters")
		}
	}
	return nil
}

// SaveConnection creates or replaces a connection. When keepPassword is set
// and the password is empty, the stored password of an existing connection
// with the same name is kept (so edits need not re-enter it).
func (q *Queue) SaveConnection(c Connection, keepPassword bool) error {
	if err := c.normalize(); err != nil {
		return err
	}
	return q.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketConnections)
		if keepPassword && c.Password == "" && !c.OSAuth {
			if old := b.Get([]byte(c.Name)); old != nil {
				var prev Connection
				if json.Unmarshal(old, &prev) == nil {
					c.Password = prev.Password // already encrypted
				}
			}
		}
		if !strings.HasPrefix(c.Password, encPrefix) {
			enc, err := q.encryptSecret(c.Password)
			if err != nil {
				return err
			}
			c.Password = enc
		}
		data, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return b.Put([]byte(c.Name), data)
	})
}

// GetConnection returns a stored connection including its password, or ErrConnNotFound.
func (q *Queue) GetConnection(name string) (Connection, error) {
	var c Connection
	err := q.db.View(func(tx *bolt.Tx) error {
		v := tx.Bucket(bucketConnections).Get([]byte(name))
		if v == nil {
			return ErrConnNotFound
		}
		return json.Unmarshal(v, &c)
	})
	if err != nil {
		return c, err
	}
	c.Password, err = q.decryptSecret(c.Password)
	return c, err
}

// ListConnections returns all connections (with passwords) sorted by name.
func (q *Queue) ListConnections() ([]Connection, error) {
	list := []Connection{}
	err := q.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketConnections).ForEach(func(_, v []byte) error {
			var c Connection
			if json.Unmarshal(v, &c) == nil {
				if pw, err := q.decryptSecret(c.Password); err == nil {
					c.Password = pw
				} else {
					c.Password = "" // unreadable; PasswordSet would then be false
				}
				list = append(list, c)
			}
			return nil
		})
	})
	sort.Slice(list, func(a, b int) bool { return list[a].Name < list[b].Name })
	return list, err
}

// DeleteConnection removes a connection; deleting a missing one is not an error.
func (q *Queue) DeleteConnection(name string) error {
	return q.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketConnections).Delete([]byte(name))
	})
}
