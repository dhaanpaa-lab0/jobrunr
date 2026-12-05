//go:build windows

package queue

import "os/exec"

// configureProcess: on Windows only the direct child is killed on timeout.
func configureProcess(cmd *exec.Cmd) {}
