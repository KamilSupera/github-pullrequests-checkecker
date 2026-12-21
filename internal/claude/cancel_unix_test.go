//go:build !windows

package claude

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Some agent CLIs are a wrapper script around the real process.
// Cancelling a review has to stop that process too: left alone it keeps
// spending tokens, and Invoke keeps waiting on the output it holds open.
func TestInvoke_CancelStopsTheWholeProcessTree(t *testing.T) {
	t.Cleanup(func() { _ = SelectAgent("claude") })
	_ = SelectAgent("claude")
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	// The wrapper starts a child that inherits stdout and stderr and
	// outlives a kill of the wrapper alone.
	script := "#!/bin/sh\nsleep 8 &\necho $! > " + pidFile + "\nwait\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := Invoke(ctx, "prompt")
		done <- err
	}()

	childPID := 0
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if raw, err := os.ReadFile(pidFile); err == nil {
			if childPID, _ = strconv.Atoi(strings.TrimSpace(string(raw))); childPID > 0 {
				break
			}
		}
	}
	if childPID == 0 {
		t.Fatal("the fake agent never started its child")
	}

	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a cancelled run must return an error")
		}
	case <-time.After(4 * time.Second):
		t.Error("Invoke was still waiting 4s after cancel")
		<-done
	}

	alive := true
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if syscall.Kill(childPID, 0) != nil {
			alive = false
			break
		}
	}
	if alive {
		t.Errorf("the agent's child process %d survived the cancel", childPID)
		_ = syscall.Kill(childPID, syscall.SIGKILL)
	}
}
