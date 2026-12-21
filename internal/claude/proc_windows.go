//go:build windows

package claude

import "os/exec"

// isolate is a no-op on Windows: cancel kills the agent process, and
// cancelWaitDelay bounds the wait for anything it started.
func isolate(cmd *exec.Cmd) {}
