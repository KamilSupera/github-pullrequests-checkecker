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

func currentModel() string { return currentSelection().model }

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

// selection is one agent+model choice.
type selection struct {
	agent agentKind
	model string
}

func (k agentKind) binary() string {
	if k == agentCursor {
		return "cursor-agent"
	}
	return "claude"
}

func (k agentKind) name() string {
	if k == agentCursor {
		return "cursor"
	}
	return "claude"
}

type selectionKey struct{}

// PinSelection returns a context that carries the agent and model
// selected right now. A run started with it keeps that choice even if
// the user selects something else before or while it runs, which is
// what lets several reviews with different models share the process.
func PinSelection(ctx context.Context) context.Context {
	return context.WithValue(ctx, selectionKey{}, currentSelection())
}

func currentSelection() selection {
	agentMu.RLock()
	defer agentMu.RUnlock()
	model := selectedModel
	if model == "" && selected == agentClaude {
		model = "opus"
	}
	return selection{agent: selected, model: model}
}

// selectionFor returns the choice pinned to ctx, or the current one.
func selectionFor(ctx context.Context) selection {
	if s, ok := ctx.Value(selectionKey{}).(selection); ok {
		return s
	}
	return currentSelection()
}

// SelectionLabel names the agent and model a run started with ctx
// uses, e.g. "claude · opus".
func SelectionLabel(ctx context.Context) string {
	sel := selectionFor(ctx)
	model := sel.model
	if model == "" {
		model = "default"
	}
	return sel.agent.name() + " · " + model
}

// agentCommand builds the exec command for the run's agent, requesting
// JSON output so the result (and, for claude, usage) can be parsed.
func agentCommand(ctx context.Context, prompt string) *exec.Cmd {
	sel := selectionFor(ctx)
	model := sel.model
	if sel.agent == agentCursor {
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
