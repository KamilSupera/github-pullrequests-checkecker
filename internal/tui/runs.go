package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/claude"
)

// reviewRun is one review pipeline in flight, keyed by its PR URL.
type reviewRun struct {
	url    string
	cancel context.CancelFunc
	steps  []stepRec // progress so far, one row per pipeline step
}

// addStep records a progress event. A finishing event replaces the
// "start" row of the same step, so each step shows as one row.
func (r *reviewRun) addStep(rec stepRec) {
	finished := rec.status == "done" || rec.status == "warn" || rec.status == "error" || rec.status == "skip"
	if finished {
		for i := len(r.steps) - 1; i >= 0; i-- {
			if r.steps[i].step == rec.step && r.steps[i].status == "start" {
				r.steps[i] = rec
				return
			}
		}
	}
	r.steps = append(r.steps, rec)
}

// currentRun is the run of the PR under the cursor, or nil.
func (m Model) currentRun() *reviewRun {
	pr, ok := m.currentPR()
	if !ok {
		return nil
	}
	return m.runs[pr.URL]
}

// currentResult is the finished review of the PR under the cursor that
// has not been dismissed yet, or nil.
func (m Model) currentResult() *reviewDoneMsg {
	pr, ok := m.currentPR()
	if !ok {
		return nil
	}
	return m.results[pr.URL]
}

// startRun starts the pipeline for url with the agent and model that
// are selected right now. An earlier result for the same PR is dropped.
func (m Model) startRun(url string) (Model, tea.Cmd) {
	if m.runs == nil {
		m.runs = map[string]*reviewRun{}
	}
	delete(m.results, url)
	ctx, cancel := context.WithCancel(claude.PinSelection(m.ctx))
	m.runs[url] = &reviewRun{url: url, cancel: cancel}
	return m, m.runPipeline(ctx, url)
}
