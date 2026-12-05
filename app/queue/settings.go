package queue

import (
	"errors"
	"regexp"
	"sort"

	bolt "go.etcd.io/bbolt"
)

const (
	maxSettingKeyLen   = 128
	maxSettingValueLen = 4096
)

var (
	settingKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

	ErrInvalidKey   = errors.New("key must be 1-128 characters: letters, digits, '_', '-' or '.'")
	ErrValueTooLong = errors.New("value must be at most 4096 characters")
)

// Setting is a global key/value pair.
type Setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ValidateSettingKey checks a setting key.
func ValidateSettingKey(key string) error {
	if len(key) == 0 || len(key) > maxSettingKeyLen || !settingKeyPattern.MatchString(key) {
		return ErrInvalidKey
	}
	return nil
}

// ListSettings returns all settings sorted by key.
func (q *Queue) ListSettings() ([]Setting, error) {
	settings := []Setting{}
	err := q.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketSettings).ForEach(func(k, v []byte) error {
			settings = append(settings, Setting{Key: string(k), Value: string(v)})
			return nil
		})
	})
	sort.Slice(settings, func(a, b int) bool { return settings[a].Key < settings[b].Key })
	return settings, err
}

// SetSetting creates or replaces a setting.
func (q *Queue) SetSetting(key, value string) error {
	if err := ValidateSettingKey(key); err != nil {
		return err
	}
	if len(value) > maxSettingValueLen {
		return ErrValueTooLong
	}
	return q.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketSettings).Put([]byte(key), []byte(value))
	})
}

// GetSetting returns a setting's value, or ErrNotFound.
func (q *Queue) GetSetting(key string) (string, error) {
	var value string
	err := q.db.View(func(tx *bolt.Tx) error {
		v := tx.Bucket(bucketSettings).Get([]byte(key))
		if v == nil {
			return ErrNotFound
		}
		value = string(v)
		return nil
	})
	return value, err
}

// DeleteSetting removes a setting; deleting a missing key is not an error.
func (q *Queue) DeleteSetting(key string) error {
	return q.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketSettings).Delete([]byte(key))
	})
}
