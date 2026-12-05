package backend

import (
	"strings"
	"testing"

	"nexussds.com/jobrunr/app/queue"
)

func TestHashPasswordLimits(t *testing.T) {
	if _, err := queue.HashPassword("abc"); err == nil {
		t.Error("short password accepted")
	}
	if _, err := queue.HashPassword(strings.Repeat("x", 73)); err == nil {
		t.Error("over-long password accepted (bcrypt would truncate)")
	}
	if h, err := queue.HashPassword("long-enough"); err != nil || !strings.HasPrefix(h, "$2") {
		t.Errorf("hash = %q, %v", h, err)
	}
}
