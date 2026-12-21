//go:build !windows

package claude

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// isolate starts the agent in a session of its own and makes cancel
// kill every process in it. An agent CLI can be a wrapper script; a
// kill of the wrapper alone leaves the real process running.
//
// A new session rather than only a new process group: the agent then
// has no controlling terminal, so it can never be stopped for touching
// the terminal the TUI owns.
func isolate(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		// A negative pid addresses the whole group the agent leads.
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
