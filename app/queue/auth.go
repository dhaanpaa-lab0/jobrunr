package queue

import (
	"bytes"
	"time"

	bolt "go.etcd.io/bbolt"
)

// The auth bucket is a small key/value store for the auth package (login
// configuration and sessions). It is kept apart from the global settings,
// which are visible to tools and scripts.

// AuthGet returns the value stored under key, or ErrNotFound.
func (q *Queue) AuthGet(key string) ([]byte, error) {
	var out []byte
	err := q.db.View(func(tx *bolt.Tx) error {
		v := tx.Bucket(bucketAuth).Get([]byte(key))
		if v == nil {
			return ErrNotFound
		}
		out = append([]byte(nil), v...)
		return nil
	})
	return out, err
}

// AuthPut stores a value.
func (q *Queue) AuthPut(key string, value []byte) error {
	return q.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketAuth).Put([]byte(key), value)
	})
}

// AuthDelete removes keys; missing keys are ignored.
func (q *Queue) AuthDelete(keys ...string) error {
	return q.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketAuth)
		for _, k := range keys {
			if err := b.Delete([]byte(k)); err != nil {
				return err
			}
		}
		return nil
	})
}

// AuthScan returns a copy of every entry whose key starts with prefix.
func (q *Queue) AuthScan(prefix string) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := q.db.View(func(tx *bolt.Tx) error {
		c := tx.Bucket(bucketAuth).Cursor()
		p := []byte(prefix)
		for k, v := c.Seek(p); k != nil && bytes.HasPrefix(k, p); k, v = c.Next() {
			out[string(k)] = append([]byte(nil), v...)
		}
		return nil
	})
	return out, err
}

// ResetAuth opens the database file directly (the server must not be running)
// and removes the stored authentication config and all sessions, which turns
// authentication off. It is the recovery path for a locked-out installation.
func ResetAuth(path string) error {
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketAuth)
		if b == nil {
			return nil
		}
		var keys [][]byte
		_ = b.ForEach(func(k, _ []byte) error { keys = append(keys, append([]byte(nil), k...)); return nil })
		for _, k := range keys {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
		// A marker stops the next start from re-seeding auth from the environment.
		return b.Put([]byte("reset"), []byte("1"))
	})
}
