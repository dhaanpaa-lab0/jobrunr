package toolmanager

import (
	"errors"
	"os"

	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
	"nexussds.com/jobrunr/app/queue"
)

// ErrSubmitPassword means a protected tool was run without (or with the wrong) password.
var ErrSubmitPassword = errors.New("this tool requires its submission password")

// SubmitProtected reports whether running the tool needs a password.
func (t *Tool) SubmitProtected() bool { return t.SubmitPasswordHash != "" }

// CheckSubmitPassword returns ErrSubmitPassword unless the tool is unprotected
// or pw matches its password.
func (t *Tool) CheckSubmitPassword(pw string) error {
	if t.SubmitPasswordHash == "" {
		return nil
	}
	if bcrypt.CompareHashAndPassword([]byte(t.SubmitPasswordHash), []byte(pw)) != nil {
		return ErrSubmitPassword
	}
	return nil
}

// SetSubmitPassword stores the bcrypt hash of pw in the tool file, or removes
// the password when pw is empty. Editing a tool otherwise keeps its password.
func SetSubmitPassword(name, pw string) error {
	p, err := toolPath(name)
	if err != nil {
		return err
	}
	tf, err := ReadToolFile(name)
	if err != nil {
		return err
	}
	tf.SubmitPasswordHash = ""
	if pw != "" {
		if tf.SubmitPasswordHash, err = queue.HashPassword(pw); err != nil {
			return errors.Join(ErrInvalidTool, err)
		}
	}
	b, err := yaml.Marshal(&tf.Tool)
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}
