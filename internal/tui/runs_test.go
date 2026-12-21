package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/github"
	"github.com/KamilSupera/github-pullrequests-checkecker/internal/pipeline"
)

// runsModel is a sized model with n PRs (URLs u1..un) and a pipeline
// stub that succeeds at once. Reviews write history, so the cache is
// pointed at a temp dir.
func runsModel(t *testing.T, n int) Model {
	t.Helper()
	t.Setenv("PRCHECK_CACHE_DIR", t.TempDir())
	m := populatedModel(120, 40)
	m.ctx, m.cancel = context.WithCancel(context.Background())
	t.Cleanup(m.cancel)
	m.runPipe = func(ctx context.Context, url string, emit func(pipeline.Event)) (*pipeline.Result, error) {
		return &pipeline.Result{ID: 1}, nil
	}
	var prs []github.PR
	for i := 1; i <= n; i++ {
		prs = append(prs, github.PR{Number: i, Title: "PR", URL: "u" + string(rune('0'+i)), Repo: "org/repo", Author: "jdoe"})
	}
	m.prsByTab = map[Tab][]github.PR{TabMine: prs}
	return m
}

func update(m Model, msg any) Model {
	next, _ := m.Update(msg)
	return next.(Model)
}

func TestProgress_GoesToItsOwnPR(t *testing.T) {
	m := runsModel(t, 2)
	m, _ = m.startRun("u1")
	m, _ = m.startRun("u2")

	m = update(m, progressMsg{url: "u2", step: "diff", status: "start", note: "fetching"})
	m = update(m, progressMsg{url: "u2", step: "diff", status: "done", note: "fetched"})
	m = update(m, progressMsg{url: "gone", step: "diff", status: "start"}) // no such run: ignored

	if n := len(m.runs["u1"].steps); n != 0 {
		t.Errorf("u1 got %d steps that belong to u2", n)
	}
	steps := m.runs["u2"].steps
	if len(steps) != 1 || steps[0].status != "done" || steps[0].note != "fetched" {
		t.Errorf("u2 steps = %+v, want one finished diff step", steps)
	}
}

func TestReviewDone_StoresResultForThatPR(t *testing.T) {
	m := runsModel(t, 2)
	m, _ = m.startRun("u1")
	m, _ = m.startRun("u2")

	m = update(m, reviewDoneMsg{url: "u1", reviewID: 5, summary: "fine"})

	if _, still := m.runs["u1"]; still {
		t.Error("u1 must stop being a run once it is done")
	}
	if _, ok := m.runs["u2"]; !ok {
		t.Error("u2 must still be running")
	}
	if res := m.results["u1"]; res == nil || res.reviewID != 5 {
		t.Errorf("results[u1] = %+v, want review 5", res)
	}
	if m.results["u2"] != nil {
		t.Error("u2 has no result yet")
	}
	if !m.reviewed["u1"] {
		t.Error("u1 must be marked reviewed")
	}
}

// The right pane shows the run of the PR under the cursor, not whatever
// happens to be running.
func TestRightPane_FollowsTheCursor(t *testing.T) {
	m := runsModel(t, 2)
	m, _ = m.startRun("u1")
	m = update(m, progressMsg{url: "u1", step: "diff", status: "start", note: "fetching unified diff"})

	if v := m.View(); !strings.Contains(v, "Running review pipeline") || !strings.Contains(v, "fetching unified diff") {
		t.Error("cursor on the running PR must show its progress")
	}
	m.cursor = 1
	if v := m.View(); strings.Contains(v, "Running review pipeline") {
		t.Error("cursor on another PR must not show that progress")
	}
}

func TestResultView_ShowsAndDismissesPerPR(t *testing.T) {
	m := runsModel(t, 2)
	m.results = map[string]*reviewDoneMsg{
		"u1": {url: "u1", reviewID: 11},
		"u2": {url: "u2", reviewID: 22},
	}
	if v := m.View(); !strings.Contains(v, "#11 posted") {
		t.Error("cursor on u1 must show u1's result")
	}
	m = update(m, key("esc")) // dismiss u1's result only
	if m.results["u1"] != nil || m.results["u2"] == nil {
		t.Errorf("esc must dismiss only the result under the cursor: %+v", m.results)
	}
	m.cursor = 1
	if v := m.View(); !strings.Contains(v, "#22 posted") {
		t.Error("cursor on u2 must show u2's result")
	}
}
