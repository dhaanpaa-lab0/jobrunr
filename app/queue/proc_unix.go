//go:build !windows

package queue

import (
	"os/exec"
	"syscall"
	"time"
)

// termGrace is how long a timed-out process group gets to exit after SIGTERM
// (letting scripts run `trap` cleanup handlers) before it is sent SIGKILL.
var termGrace = 5 * time.Second

// configureProcess puts the command in its own process group and makes a
// context cancellation (timeout) stop the whole group: SIGTERM first, then
// SIGKILL after termGrace for anything still running. This way children
// spawned by a script cannot outlive it or keep its output pipe open.
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		pgid := cmd.Process.Pid
		time.AfterFunc(termGrace, func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
		return syscall.Kill(-pgid, syscall.SIGTERM)
	}
}
