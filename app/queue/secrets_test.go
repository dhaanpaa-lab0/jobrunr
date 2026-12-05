package queue

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func rawConn(t *testing.T, q *Queue, name string) Connection {
	t.Helper()
	var c Connection
	err := q.db.View(func(tx *bolt.Tx) error {
		return json.Unmarshal(tx.Bucket(bucketConnections).Get([]byte(name)), &c)
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestConnectionPasswordEncryptedAtRest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q.db")
	q, err := Open(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SaveConnection(Connection{Name: "main", Host: "db", Database: "app", User: "me", Password: "hunter22"}, false); err != nil {
		t.Fatal(err)
	}
	if raw := rawConn(t, q, "main").Password; !strings.HasPrefix(raw, encPrefix) || strings.Contains(raw, "hunter22") {
		t.Fatalf("stored password not encrypted: %q", raw)
	}
	if got, _ := q.GetConnection("main"); got.Password != "hunter22" {
		t.Fatalf("decrypted = %q", got.Password)
	}
	// Editing with a blank password keeps the (still encrypted) one.
	if err := q.SaveConnection(Connection{Name: "main", Host: "db2", Database: "app", User: "me"}, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := q.GetConnection("main"); got.Password != "hunter22" || got.Host != "db2" {
		t.Fatalf("after keep: %+v", got)
	}
	// Legacy plaintext rows are encrypted on the next start.
	q.db.Update(func(tx *bolt.Tx) error {
		d, _ := json.Marshal(Connection{Name: "old", Host: "h", Database: "d", User: "u", Password: "plain"})
		return tx.Bucket(bucketConnections).Put([]byte("old"), d)
	})
	q.Close()
	q, err = Open(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if raw := rawConn(t, q, "old").Password; !strings.HasPrefix(raw, encPrefix) {
		t.Fatalf("legacy row not migrated: %q", raw)
	}
	if got, _ := q.GetConnection("old"); got.Password != "plain" {
		t.Fatalf("migrated = %q", got.Password)
	}
}

func TestRekeyAndExport(t *testing.T) {
	t.Setenv(secretKeyEnv, "")
	path := filepath.Join(t.TempDir(), "q.db")
	q, err := Open(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	q.SaveConnection(Connection{Name: "a", Host: "h", Database: "d", User: "u", Password: "pw-one"}, false)
	oldRaw, oldKey := rawConn(t, q, "a").Password, q.ExportKey()
	if err := q.Rekey(); err != nil {
		t.Fatal(err)
	}
	if q.ExportKey() == oldKey || rawConn(t, q, "a").Password == oldRaw {
		t.Fatal("key/ciphertext unchanged after rekey")
	}
	if got, _ := q.GetConnection("a"); got.Password != "pw-one" {
		t.Fatalf("after rekey = %q", got.Password)
	}
	newKey := q.ExportKey()
	q.Close()

	// Restart: the key file holds the new key.
	q, _ = Open(path, 1)
	if got, _ := q.GetConnection("a"); got.Password != "pw-one" {
		t.Fatalf("after restart = %q", got.Password)
	}
	q.Close()

	// The exported key works as the environment variable and then blocks rekeying.
	t.Setenv(secretKeyEnv, newKey)
	q, _ = Open(path, 1)
	defer q.Close()
	if got, _ := q.GetConnection("a"); got.Password != "pw-one" {
		t.Fatalf("with env key = %q", got.Password)
	}
	if src, can := q.KeyInfo(); src != KeySourceEnv || can || q.Rekey() == nil {
		t.Fatal("rekey must be refused when the key comes from the environment")
	}
}
