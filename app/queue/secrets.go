package queue

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// Connection passwords are encrypted at rest with AES-256-GCM. The key comes from
// JOBRUNR_SECRET_KEY (a base64 32-byte key as exported by the web UI, or any string,
// which is hashed to 32 bytes) or, when that is unset, from a
// key file next to the database ("<db>.key", mode 0600, created on first start).
// Keeping the key outside the database means a copy of the database file alone
// does not reveal the passwords. Losing the key makes stored passwords unreadable.

const (
	secretKeyEnv = "JOBRUNR_SECRET_KEY"
	encPrefix    = "enc:v1:"
)

var ErrSecretUnreadable = errors.New("stored password cannot be decrypted (wrong or missing secret key)")

// Key sources reported by KeyInfo.
const (
	KeySourceEnv  = "env"
	KeySourceFile = "file"
)

// parseEnvKey accepts a base64 encoded 32-byte key (what Export gives) as is; any
// other string is hashed to 32 bytes.
func parseEnvKey(v string) []byte {
	if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v)); err == nil && len(raw) == 32 {
		return raw
	}
	sum := sha256.Sum256([]byte(v))
	return sum[:]
}

func loadSecretKey(dbPath string) (key []byte, source, keyPath string, err error) {
	keyPath = dbPath + ".key"
	if v := os.Getenv(secretKeyEnv); v != "" {
		return parseEnvKey(v), KeySourceEnv, keyPath, nil
	}
	if b, rerr := os.ReadFile(keyPath); rerr == nil {
		key, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if derr != nil || len(key) != 32 {
			return nil, "", "", fmt.Errorf("secret key file %s is invalid", keyPath)
		}
		return key, KeySourceFile, keyPath, nil
	} else if !os.IsNotExist(rerr) {
		return nil, "", "", rerr
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, "", "", err
	}
	if err := writeKeyFile(keyPath, key); err != nil {
		return nil, "", "", err
	}
	return key, KeySourceFile, keyPath, nil
}

// writeKeyFile atomically replaces the key file.
func writeKeyFile(path string, key []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(base64.StdEncoding.EncodeToString(key)+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// KeyInfo reports where the encryption key comes from and whether Rekey can replace it.
func (q *Queue) KeyInfo() (source string, canRekey bool) {
	return q.keySource, q.keySource == KeySourceFile
}

// ExportKey returns the key as base64, usable as the JOBRUNR_SECRET_KEY value.
func (q *Queue) ExportKey() string {
	q.keyMu.RLock()
	defer q.keyMu.RUnlock()
	return base64.StdEncoding.EncodeToString(q.secretKey)
}

// Rekey generates a new random key, re-encrypts every stored connection password with
// it and replaces the key file. It is refused while the key is supplied by the
// environment, because the new key could not be persisted there.
func (q *Queue) Rekey() error {
	if q.keySource != KeySourceFile {
		return fmt.Errorf("the key is set by %s; change it there and restart", secretKeyEnv)
	}
	newKey := make([]byte, 32)
	if _, err := rand.Read(newKey); err != nil {
		return err
	}
	var oldKey []byte
	swapped := false
	err := q.db.Update(func(tx *bolt.Tx) error {
		q.keyMu.Lock() // after the database lock, like every other writer
		defer q.keyMu.Unlock()
		oldKey = q.secretKey
		b := tx.Bucket(bucketConnections)
		type kv struct{ k, v []byte }
		var updates []kv
		err := b.ForEach(func(k, v []byte) error {
			var c Connection
			if json.Unmarshal(v, &c) != nil || c.Password == "" {
				return nil
			}
			plain, err := decryptWith(oldKey, c.Password)
			if err != nil {
				return fmt.Errorf("connection %q: %w", k, err)
			}
			if c.Password, err = encryptWith(newKey, plain); err != nil {
				return err
			}
			data, err := json.Marshal(c)
			if err != nil {
				return err
			}
			updates = append(updates, kv{append([]byte(nil), k...), data})
			return nil
		})
		if err != nil {
			return err
		}
		for _, u := range updates {
			if err := b.Put(u.k, u.v); err != nil {
				return err
			}
		}
		if err := writeKeyFile(q.keyPath, newKey); err != nil {
			return err
		}
		q.secretKey, swapped = newKey, true
		return nil
	})
	if err != nil && swapped { // commit failed after the swap: go back to the old key
		q.keyMu.Lock()
		q.secretKey = oldKey
		q.keyMu.Unlock()
		writeKeyFile(q.keyPath, oldKey)
	}
	return err
}

func gcmFor(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func encryptWith(key []byte, plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	g, err := gcmFor(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return encPrefix + base64.StdEncoding.EncodeToString(g.Seal(nonce, nonce, []byte(plain), nil)), nil
}

// decryptWith reverses encryptWith; values without the prefix are legacy plaintext.
func decryptWith(key []byte, s string) (string, error) {
	if !strings.HasPrefix(s, encPrefix) {
		return s, nil
	}
	raw, err := base64.StdEncoding.DecodeString(s[len(encPrefix):])
	g, gerr := gcmFor(key)
	if err != nil || gerr != nil || len(raw) < g.NonceSize() {
		return "", ErrSecretUnreadable
	}
	plain, err := g.Open(nil, raw[:g.NonceSize()], raw[g.NonceSize():], nil)
	if err != nil {
		return "", ErrSecretUnreadable
	}
	return string(plain), nil
}

func (q *Queue) encryptSecret(plain string) (string, error) {
	q.keyMu.RLock()
	defer q.keyMu.RUnlock()
	return encryptWith(q.secretKey, plain)
}

func (q *Queue) decryptSecret(s string) (string, error) {
	q.keyMu.RLock()
	defer q.keyMu.RUnlock()
	return decryptWith(q.secretKey, s)
}

// encryptStoredConnections converts any plaintext connection passwords to ciphertext.
func (q *Queue) encryptStoredConnections() error {
	return q.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketConnections)
		type kv struct{ k, v []byte }
		var updates []kv
		err := b.ForEach(func(k, v []byte) error {
			var c Connection
			if json.Unmarshal(v, &c) != nil || c.Password == "" || strings.HasPrefix(c.Password, encPrefix) {
				return nil
			}
			enc, err := q.encryptSecret(c.Password)
			if err != nil {
				return err
			}
			c.Password = enc
			data, err := json.Marshal(c)
			if err != nil {
				return err
			}
			updates = append(updates, kv{append([]byte(nil), k...), data})
			return nil
		})
		if err != nil {
			return err
		}
		for _, u := range updates {
			if err := b.Put(u.k, u.v); err != nil {
				return err
			}
		}
		return nil
	})
}
