package claude

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
)

// agentKind is the backend CLI prcheck shells out to for model calls.
type agentKind int

const (
	agentClaude agentKind = iota
	agentCursor
)

var (
	agentMu       sync.RWMutex
	selected      = agentClaude
	selectedModel string // "" = opus for claude, cursor CLI's own default for cursor
)

// SelectAgent sets the backend CLI by name. Empty or "claude" selects the
// Claude CLI (default); "cursor" or "cursor-agent" selects Cursor's CLI.
// Unknown names return an error.
func SelectAgent(name string) error {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "claude":
		setAgent(agentClaude)
	case "cursor", "cursor-agent":
		setAgent(agentCursor)
	default:
		return fmt.Errorf("unknown agent %q (want \"claude\" or \"cursor\")", name)
	}
	return nil
}

func setAgent(k agentKind) {
	agentMu.Lock()
	if k != selected {
		selectedModel = "" // model lists differ per agent
	}
	selected = k
	agentMu.Unlock()
}

// SelectModel sets the model passed to the agent CLI via --model.
// "default" or "" clears the override so the CLI picks its own.
func SelectModel(name string) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "default" {
		name = ""
	}
	agentMu.Lock()
	selectedModel = name
	agentMu.Unlock()
}

func currentModel() string {
	agentMu.RLock()
	defer agentMu.RUnlock()
	if selectedModel == "" && selected == agentClaude {
		return "opus"
	}
	return selectedModel
}

// ModelName returns a short human label for the selected model.
func ModelName() string {
	if m := currentModel(); m != "" {
		return m
	}
	return "default"
}

// Models lists the selectable model names for the current agent, in
// display order. Claude entries are version-less aliases so the CLI
// resolves the latest model; opus is first and the default.
func Models() []string {
	if currentAgent() == agentCursor {
		return []string{"default", "sonnet-4.5", "sonnet-4.5-thinking", "opus-4.1", "gpt-5"}
	}
	return []string{"opus", "fable", "sonnet", "haiku"}
}

// ModelDesc returns a short human description for a model option, or ""
// when there is nothing useful to add.
func ModelDesc(name string) string {
	switch name {
	case "default":
		return "whatever the " + AgentBinary() + " CLI is configured to use"
	case "fable":
		return "latest Fable — most capable"
	case "opus":
		return "latest Opus — strong reasoning (default)"
	case "sonnet":
		return "latest Sonnet — balanced speed/quality"
	case "haiku":
		return "latest Haiku — fastest, cheapest"
	}
	return ""
}

func currentAgent() agentKind {
	agentMu.RLock()
	defer agentMu.RUnlock()
	return selected
}

// AgentBinary returns the executable name for the selected agent, for
// PATH validation at startup.
func AgentBinary() string {
	if currentAgent() == agentCursor {
		return "cursor-agent"
	}
	return "claude"
}

// AgentName returns a short human label for the selected agent.
func AgentName() string {
	if currentAgent() == agentCursor {
		return "cursor"
	}
	return "claude"
}

// AgentRecordsUsage reports whether the selected agent's JSON output
// includes token/cost data. Cursor does not.
func AgentRecordsUsage() bool {
	return currentAgent() == agentClaude
}

// Agents lists the selectable agent names, in display order.
func Agents() []string { return []string{"claude", "cursor"} }

// BinaryForAgent returns the executable name a given agent name resolves
// to (for PATH checks). Unknown names fall back to the claude binary.
func BinaryForAgent(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "cursor", "cursor-agent":
		return "cursor-agent"
	default:
		return "claude"
	}
}

// agentCommand builds the exec command for the selected agent, requesting
// JSON output so the result (and, for claude, usage) can be parsed.
func agentCommand(ctx context.Context, prompt string) *exec.Cmd {
	model := currentModel()
	if currentAgent() == agentCursor {
		// cursor-agent: -p/--print is boolean, prompt is positional,
		// -f forces headless execution (no tool-approval prompts).
		args := []string{"-p", "--output-format", "json", "-f"}
		if model != "" {
			args = append(args, "--model", model)
		}
		return exec.CommandContext(ctx, "cursor-agent", append(args, prompt)...)
	}
	args := []string{"-p", prompt, "--output-format", "json"}
	if model != "" {
		args = append(args, "--model", model)
	}
	return exec.CommandContext(ctx, "claude", args...)
}
