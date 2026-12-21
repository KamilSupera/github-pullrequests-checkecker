package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSelectAgent(t *testing.T) {
	t.Cleanup(func() { _ = SelectAgent("claude") })

	cases := map[string]struct {
		bin     string
		records bool
		name    string
	}{
		"":             {"claude", true, "claude"},
		"claude":       {"claude", true, "claude"},
		"cursor":       {"cursor-agent", false, "cursor"},
		"cursor-agent": {"cursor-agent", false, "cursor"},
		"CURSOR":       {"cursor-agent", false, "cursor"},
	}
	for name, want := range cases {
		if err := SelectAgent(name); err != nil {
			t.Fatalf("SelectAgent(%q) err: %v", name, err)
		}
		if AgentBinary() != want.bin {
			t.Errorf("SelectAgent(%q): binary = %q, want %q", name, AgentBinary(), want.bin)
		}
		if AgentRecordsUsage() != want.records {
			t.Errorf("SelectAgent(%q): recordsUsage = %v, want %v", name, AgentRecordsUsage(), want.records)
		}
		if AgentName() != want.name {
			t.Errorf("SelectAgent(%q): name = %q, want %q", name, AgentName(), want.name)
		}
	}

	if err := SelectAgent("gpt"); err == nil {
		t.Error("SelectAgent(\"gpt\") should error")
	}
}

func TestSelectModel(t *testing.T) {
	t.Cleanup(func() { _ = SelectAgent("claude"); SelectModel("default") })

	SelectModel("opus")
	if ModelName() != "opus" {
		t.Errorf("ModelName() = %q, want opus", ModelName())
	}
	args := agentCommand(t.Context(), "p").Args
	if args[len(args)-2] != "--model" || args[len(args)-1] != "opus" {
		t.Errorf("claude args missing --model opus: %v", args)
	}

	SelectModel("default")
	if ModelName() != "opus" {
		t.Errorf("claude default ModelName() = %q, want opus", ModelName())
	}
	args = agentCommand(t.Context(), "p").Args
	if args[len(args)-2] != "--model" || args[len(args)-1] != "opus" {
		t.Errorf("claude default must pass --model opus: %v", args)
	}

	// Switching agents resets the model — the lists differ.
	SelectModel("opus")
	_ = SelectAgent("cursor")
	if ModelName() != "default" {
		t.Errorf("model after agent switch = %q, want default", ModelName())
	}
	SelectModel("gpt-5")
	args = agentCommand(t.Context(), "p").Args
	// cursor keeps the prompt positional and last.
	if args[len(args)-1] != "p" || args[len(args)-3] != "--model" || args[len(args)-2] != "gpt-5" {
		t.Errorf("cursor args wrong: %v", args)
	}
}

// writeFakeBin drops an executable on PATH that echoes body, under an
// arbitrary name (so we can stub cursor-agent as well as claude).
func writeFakeBin(t *testing.T, name, body string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncat <<'EOF'\n" + body + "\nEOF\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake %s: %v", name, err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestInvoke_CursorAgent(t *testing.T) {
	resetUsage()
	if err := SelectAgent("cursor"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = SelectAgent("claude"); resetUsage() })

	// Cursor envelope: has type+result, no usage/cost.
	env := `{"type":"result","subtype":"success","is_error":false,` +
		`"result":"{\"summary\":\"ok\",\"comments\":[]}","session_id":"s1","request_id":"r1"}`
	writeFakeBin(t, "cursor-agent", env)

	r, err := Invoke(t.Context(), "p")
	if err != nil {
		t.Fatalf("Invoke (cursor) err: %v", err)
	}
	if r.Summary != "ok" {
		t.Errorf("Summary = %q, want ok", r.Summary)
	}
	u := SessionUsage()
	if u.Calls != 1 {
		t.Errorf("calls = %d, want 1", u.Calls)
	}
	if u.InputTokens != 0 || u.OutputTokens != 0 || u.CostUSD != 0 {
		t.Errorf("cursor should report no token usage, got %+v", u)
	}
	if AgentRecordsUsage() {
		t.Error("AgentRecordsUsage() should be false for cursor")
	}
}

func TestRunAgentFailureSurfacesResult(t *testing.T) {
	SelectAgent("claude")
	dir := t.TempDir()
	script := "#!/bin/sh\necho '{\"type\":\"result\",\"is_error\":true,\"result\":\"model not found\"}'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	_, err := runAgent(t.Context(), "p")
	if err == nil || !strings.Contains(err.Error(), "model not found") {
		t.Fatalf("want error with CLI result, got %v", err)
	}
}

// A queued review must run with the agent and model that were selected
// when it was queued, whatever the user picks for the next one.
func TestPinSelection_SurvivesLaterChanges(t *testing.T) {
	t.Cleanup(func() { _ = SelectAgent("claude"); SelectModel("") })
	_ = SelectAgent("claude")
	SelectModel("haiku")
	pinned := PinSelection(t.Context())

	SelectModel("sonnet")
	args := agentCommand(pinned, "p").Args
	if args[len(args)-2] != "--model" || args[len(args)-1] != "haiku" {
		t.Errorf("pinned run must keep --model haiku: %v", args)
	}
	args = agentCommand(t.Context(), "p").Args
	if args[len(args)-1] != "sonnet" {
		t.Errorf("an unpinned run follows the current model: %v", args)
	}

	_ = SelectAgent("cursor")
	if got := agentCommand(pinned, "p").Args[0]; got != "claude" {
		t.Errorf("pinned run switched binary to %q", got)
	}
	if got := agentCommand(t.Context(), "p").Args[0]; got != "cursor-agent" {
		t.Errorf("an unpinned run follows the current agent, got %q", got)
	}
}

func TestSelectionLabel(t *testing.T) {
	t.Cleanup(func() { _ = SelectAgent("claude"); SelectModel("") })
	_ = SelectAgent("claude")
	SelectModel("haiku")
	pinned := PinSelection(t.Context())
	_ = SelectAgent("cursor")

	if got := SelectionLabel(pinned); got != "claude · haiku" {
		t.Errorf("pinned label = %q", got)
	}
	if got := SelectionLabel(t.Context()); got != "cursor · default" {
		t.Errorf("unpinned label = %q", got)
	}
}
