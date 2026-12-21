package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/claude"
)

// maxParallelLimit is the most reviews that may run at the same time.
const maxParallelLimit = 3

// reviewRun is one review that is queued or running, keyed by its PR
// URL.
type reviewRun struct {
	url string
	// ctx is made when the review is queued. It carries the agent and
	// model selected at that moment, so a review that waits still runs
	// with what was picked for it.
	ctx      context.Context
	cancel   context.CancelFunc
	running  bool      // false while it waits in the queue
	canceled bool      // cancel requested; the process is still ending
	steps    []stepRec // progress so far, one row per pipeline step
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

// WithMaxParallel sets how many reviews may run at once, clamped to
// 1..maxParallelLimit.
func (m Model) WithMaxParallel(n int) Model {
	if n < 1 {
		n = 1
	}
	if n > maxParallelLimit {
		n = maxParallelLimit
	}
	m.maxParallel = n
	return m
}

// parallelLimit is the effective limit; a Model that never had one set
// gets the maximum.
func (m Model) parallelLimit() int {
	if m.maxParallel < 1 {
		return maxParallelLimit
	}
	return m.maxParallel
}

// runCounts reports how many reviews are running and how many wait.
func (m Model) runCounts() (running, queued int) {
	for _, run := range m.runs {
		if run.running {
			running++
		} else {
			queued++
		}
	}
	return
}

// prLabel names a PR in status messages: "#123" when the URL is a pull
// request URL, the URL itself otherwise.
func prLabel(url string) string {
	if i := strings.LastIndex(url, "/pull/"); i >= 0 {
		return "#" + url[i+len("/pull/"):]
	}
	return url
}

// enqueue puts a review of url in the queue with the agent and model
// selected right now, and starts it if a slot is free. A PR that is
// already queued or running is left alone; an earlier result for it is
// dropped.
func (m Model) enqueue(url string) (Model, tea.Cmd) {
	if m.runs == nil {
		m.runs = map[string]*reviewRun{}
	}
	if m.runs[url] != nil {
		m.statusMsg = "already under review: " + prLabel(url)
		return m, nil
	}
	delete(m.results, url)
	ctx, cancel := context.WithCancel(claude.PinSelection(m.ctx))
	m.runs[url] = &reviewRun{url: url, ctx: ctx, cancel: cancel}
	m.queue = append(m.queue, url)
	return m.startQueued()
}

// startQueued starts waiting reviews, oldest first, while fewer than
// the limit are running. Call it whenever a review is queued or ends.
func (m Model) startQueued() (Model, tea.Cmd) {
	running, _ := m.runCounts()
	var cmds []tea.Cmd
	for running < m.parallelLimit() && len(m.queue) > 0 {
		url := m.queue[0]
		m.queue = m.queue[1:]
		run := m.runs[url]
		if run == nil {
			continue
		}
		run.running = true
		running++
		cmds = append(cmds, m.runPipeline(run.ctx, url))
	}
	return m, tea.Batch(cmds...)
}

// cancelRun cancels the review of url. One that still waits leaves the
// queue at once. One that runs keeps its slot until its process has
// ended (reviewDoneMsg), so the limit holds while it winds down.
func (m Model) cancelRun(url string) Model {
	run := m.runs[url]
	if run == nil {
		return m
	}
	run.cancel()
	if run.running {
		run.canceled = true
		m.statusMsg = "cancelling review: " + prLabel(url)
		return m
	}
	delete(m.runs, url)
	queue := make([]string, 0, len(m.queue))
	for _, u := range m.queue {
		if u != url {
			queue = append(queue, u)
		}
	}
	m.queue = queue
	m.statusMsg = "removed from the review queue: " + prLabel(url)
	return m
}

// unreachable reports whether no tab lists url any more, so no row can
// show its result. A tab without a list is still loading or failed to
// load; the PR may be in that one, so the answer is then no.
func (m Model) unreachable(url string) bool {
	for _, tab := range []Tab{TabMine, TabReview, TabMentioned} {
		prs := m.prsByTab[tab]
		if prs == nil {
			return false
		}
		for _, pr := range prs {
			if pr.URL == url {
				return false
			}
		}
	}
	return true
}

// pruneResults drops the results of PRs that left every tab.
func (m Model) pruneResults() Model {
	for url := range m.results {
		if m.unreachable(url) {
			delete(m.results, url)
		}
	}
	return m
}

// cancelAll cancels every review that is queued or running. It is the
// only way to reach a review whose PR is not in the visible list.
func (m Model) cancelAll() Model {
	n := 0
	for url, run := range m.runs {
		if run.canceled {
			continue // already on its way out
		}
		m = m.cancelRun(url)
		n++
	}
	if n == 0 {
		m.statusMsg = "no reviews to cancel"
		return m
	}
	m.statusMsg = fmt.Sprintf("cancelled %d review(s)", n)
	return m
}

// qCancelsReview reports whether q would cancel the review under the
// cursor instead of quitting. Once a quit is pending, q confirms it.
func (m Model) qCancelsReview() bool {
	run := m.currentRun()
	return run != nil && !run.canceled && !m.quitArmed
}

// tryQuit quits, unless reviews are in flight: quitting cancels them
// all, so the first request only arms it and asks for a second.
func (m Model) tryQuit(key string) (Model, tea.Cmd) {
	if len(m.runs) > 0 && !m.quitArmed {
		m.quitArmed = true
		m.statusMsg = fmt.Sprintf("%d review(s) in progress: press %s again to cancel them and quit", len(m.runs), key)
		return m, nil
	}
	m.cancel()
	return m, tea.Quit
}
