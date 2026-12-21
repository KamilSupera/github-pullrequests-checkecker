package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/cache"
	"github.com/KamilSupera/github-pullrequests-checkecker/internal/claude"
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
	m, _ = m.enqueue("u1")
	m, _ = m.enqueue("u2")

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
	m, _ = m.enqueue("u1")
	m, _ = m.enqueue("u2")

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
	m, _ = m.enqueue("u1")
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

func counts(m Model) (running, queued int) { return m.runCounts() }

func enqueueAll(m Model, urls ...string) Model {
	for _, u := range urls {
		m, _ = m.enqueue(u)
	}
	return m
}

func TestQueue_RunsAtMostThreeAtOnce(t *testing.T) {
	m := enqueueAll(runsModel(t, 5), "u1", "u2", "u3", "u4", "u5")
	if r, q := counts(m); r != 3 || q != 2 {
		t.Fatalf("running=%d queued=%d, want 3 and 2", r, q)
	}
	for _, u := range []string{"u1", "u2", "u3"} {
		if !m.runs[u].running {
			t.Errorf("%s should be running", u)
		}
	}
	if len(m.queue) != 2 || m.queue[0] != "u4" || m.queue[1] != "u5" {
		t.Errorf("queue = %v, want [u4 u5]", m.queue)
	}
}

func TestQueue_NextStartsWhenOneFinishes(t *testing.T) {
	m := enqueueAll(runsModel(t, 5), "u1", "u2", "u3", "u4", "u5")
	next, cmd := m.Update(reviewDoneMsg{url: "u2", reviewID: 7})
	m = next.(Model)
	if cmd == nil {
		t.Error("finishing a review must start the next queued one")
	}
	if !m.runs["u4"].running || m.runs["u5"].running {
		t.Errorf("u4 must start and u5 keep waiting: u4=%v u5=%v", m.runs["u4"].running, m.runs["u5"].running)
	}
	if r, q := counts(m); r != 3 || q != 1 {
		t.Errorf("running=%d queued=%d, want 3 and 1", r, q)
	}
}

func TestQueue_LimitIsConfigurable(t *testing.T) {
	m := enqueueAll(runsModel(t, 3).WithMaxParallel(1), "u1", "u2", "u3")
	if r, q := counts(m); r != 1 || q != 2 {
		t.Errorf("limit 1: running=%d queued=%d, want 1 and 2", r, q)
	}
	for in, want := range map[int]int{0: 1, -4: 1, 2: 2, 3: 3, 9: 3} {
		if got := (Model{}).WithMaxParallel(in).parallelLimit(); got != want {
			t.Errorf("WithMaxParallel(%d) limit = %d, want %d", in, got, want)
		}
	}
	if got := (Model{}).parallelLimit(); got != 3 {
		t.Errorf("default limit = %d, want 3", got)
	}
}

func TestQueue_SamePRIsNotQueuedTwice(t *testing.T) {
	m := enqueueAll(runsModel(t, 2), "u1", "u1")
	if len(m.runs) != 1 {
		t.Errorf("runs = %d, want 1", len(m.runs))
	}
}

func TestEnter_QueuesAReviewWhileAnotherRuns(t *testing.T) {
	m := enqueueAll(runsModel(t, 2), "u1")
	m.cursor = 1
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.selectingModel {
		t.Fatal("Enter must open the model picker even while another review runs")
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.runs["u2"] == nil || !m.runs["u2"].running {
		t.Errorf("u2 must be running next to u1: %+v", m.runs["u2"])
	}
}

func TestEnter_DoesNotRestartARunningReview(t *testing.T) {
	m := enqueueAll(runsModel(t, 1), "u1")
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.selectingModel {
		t.Error("Enter on a PR that is already under review must not open the picker")
	}
}

func TestCancel_QueuedReviewIsRemovedAtOnce(t *testing.T) {
	m := enqueueAll(runsModel(t, 2).WithMaxParallel(1), "u1", "u2")
	m.cursor = 1 // u2, queued
	next, cmd := m.Update(key("q"))
	m = next.(Model)
	if cmd != nil {
		t.Error("q on a queued review must not quit")
	}
	if m.runs["u2"] != nil || len(m.queue) != 0 {
		t.Errorf("u2 must leave the queue: runs=%v queue=%v", m.runs["u2"], m.queue)
	}
	if m.runs["u1"] == nil || !m.runs["u1"].running {
		t.Error("u1 must keep running")
	}
}

func TestCancel_RunningReviewHoldsItsSlotUntilItEnds(t *testing.T) {
	m := enqueueAll(runsModel(t, 2).WithMaxParallel(1), "u1", "u2")
	ctx := m.runs["u1"].ctx
	m = update(m, key("q")) // cursor is on u1
	if !m.runs["u1"].canceled || ctx.Err() == nil {
		t.Fatal("q must cancel the review under the cursor")
	}
	if m.runs["u2"].running {
		t.Error("u2 must wait until u1's process has ended")
	}
	m = update(m, reviewDoneMsg{url: "u1", err: context.Canceled})
	if m.runs["u1"] != nil || m.results["u1"] != nil {
		t.Error("a cancelled review leaves no run and no result")
	}
	if !m.runs["u2"].running {
		t.Error("u2 must start once the slot is free")
	}
}

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestQuit_AsksTwiceWhileReviewsRun(t *testing.T) {
	m := enqueueAll(runsModel(t, 2), "u1")
	m.cursor = 1 // a PR without a run
	next, cmd := m.Update(key("q"))
	m = next.(Model)
	if isQuit(cmd) {
		t.Fatal("the first q must not quit while a review runs")
	}
	if !strings.Contains(m.statusMsg, "again") {
		t.Errorf("status must ask for a second q: %q", m.statusMsg)
	}
	if _, cmd = m.Update(key("q")); !isQuit(cmd) {
		t.Error("the second q must quit")
	}

	// Any other key in between withdraws the request.
	m = update(m, key("j"))
	if _, cmd = m.Update(key("q")); isQuit(cmd) {
		t.Error("q after another key must ask again")
	}
}

func TestQuit_IsImmediateWithoutReviews(t *testing.T) {
	if _, cmd := runsModel(t, 1).Update(key("q")); !isQuit(cmd) {
		t.Error("q must quit at once when nothing runs")
	}
}

func TestBatch_QueuesEveryBookmarkOnce(t *testing.T) {
	m := runsModel(t, 4)
	m.bookmarks = &cache.BookmarkStore{URLs: map[string]bool{"u1": true, "u2": true, "u3": true, "u4": true}}
	m = update(m, key("B"))
	if r, q := counts(m); r != 3 || q != 1 {
		t.Fatalf("running=%d queued=%d, want 3 and 1", r, q)
	}
	m = update(m, key("B"))
	if len(m.runs) != 4 {
		t.Errorf("a second B must not queue anything twice: %d runs", len(m.runs))
	}
}

// A review that waits in the queue starts with the context made when it
// was queued, which is what carries its agent and model.
func TestQueuedReviewStartsWithItsOwnContext(t *testing.T) {
	m := runsModel(t, 2).WithMaxParallel(1)
	got := map[string]context.Context{}
	m.runPipe = func(ctx context.Context, url string, emit func(pipeline.Event)) (*pipeline.Result, error) {
		got[url] = ctx
		return &pipeline.Result{ID: 1}, nil
	}
	m = enqueueAll(m, "u1", "u2")
	want := m.runs["u2"].ctx
	_, cmd := m.Update(reviewDoneMsg{url: "u1", reviewID: 1})
	if cmd == nil {
		t.Fatal("u2 must start")
	}
	cmd() // run the pipeline command for u2
	if got["u2"] != want {
		t.Error("u2 ran with a different context than the one it was queued with")
	}
}

// rowFor returns the list row of the PR with the given number.
func rowFor(t *testing.T, m Model, number string) string {
	t.Helper()
	lines, _, _ := m.listLines()
	for _, l := range lines {
		if strings.Contains(l, "#"+number+" ") {
			return l
		}
	}
	t.Fatalf("no row for #%s", number)
	return ""
}

func TestGutter_ShowsReviewState(t *testing.T) {
	m := enqueueAll(runsModel(t, 5).WithMaxParallel(1), "u1", "u2")
	m.results = map[string]*reviewDoneMsg{
		"u3": {url: "u3", err: context.DeadlineExceeded},
		"u4": {url: "u4", reviewID: 9},
	}
	m.bookmarks = &cache.BookmarkStore{URLs: map[string]bool{"u2": true, "u5": true}}
	for number, want := range map[string]string{
		"1": "▶", // running
		"2": "⧗", // queued, and it outranks the bookmark star
		"3": "!", // failed
		"4": "✓", // result ready
		"5": "★", // nothing in flight: the usual mark
	} {
		if row := rowFor(t, m, number); !strings.Contains(row, want) {
			t.Errorf("row #%s = %q, want mark %q", number, row, want)
		}
	}
	if row := rowFor(t, m, "2"); strings.Contains(row, "★") {
		t.Errorf("queued row must show the queue mark instead of the star: %q", row)
	}
}

func TestFooter_ShowsReviewQueue(t *testing.T) {
	m := runsModel(t, 3).WithMaxParallel(1)
	if strings.Contains(m.View(), "review queue:") {
		t.Error("no queue line when nothing is in flight")
	}
	m = enqueueAll(m, "u1", "u2", "u3")
	v := m.View()
	if !strings.Contains(v, "review queue: 1 running · 2 queued") {
		t.Errorf("view lacks the queue line:\n%s", v)
	}
	if h := lipgloss.Height(v); h > 40 {
		t.Errorf("view is %d rows tall on a 40-row terminal", h)
	}
}

func TestRightPane_QueuedAndCancelling(t *testing.T) {
	m := enqueueAll(runsModel(t, 2).WithMaxParallel(1), "u1", "u2")
	m.cursor = 1
	if v := m.View(); !strings.Contains(v, "Queued for review") || strings.Contains(v, "Running review pipeline") {
		t.Error("a queued PR must say it is queued, not running")
	}
	m.cursor = 0
	m = update(m, key("q"))
	if v := m.View(); !strings.Contains(v, "Cancelling review") {
		t.Error("a cancelled PR must say it is being cancelled")
	}
}

// q can land after the pipeline already posted the review. The review
// exists on GitHub then, so the app must not call it cancelled.
func TestCancel_ReviewThatStillGotPostedKeepsItsResult(t *testing.T) {
	m := enqueueAll(runsModel(t, 1), "u1")
	m = update(m, key("q"))
	m = update(m, reviewDoneMsg{url: "u1", reviewID: 9, summary: "posted anyway"})
	if res := m.results["u1"]; res == nil || res.reviewID != 9 {
		t.Errorf("a posted review must keep its result, got %+v", res)
	}
	if !m.reviewed["u1"] {
		t.Error("a posted review must mark the PR reviewed")
	}
}

func TestQuit_SecondKeyQuitsEvenOnAPRUnderReview(t *testing.T) {
	m := enqueueAll(runsModel(t, 1), "u1") // cursor is on u1
	m = update(m, tea.KeyMsg{Type: tea.KeyCtrlC})
	if !strings.Contains(m.statusMsg, "again") {
		t.Fatalf("Ctrl+C must ask for confirmation: %q", m.statusMsg)
	}
	next, cmd := m.Update(key("q"))
	if !isQuit(cmd) {
		t.Error("q after the prompt must quit, not cancel the review under the cursor")
	}
	if ctx := next.(Model).runs["u1"].ctx; ctx.Err() == nil {
		t.Error("quitting must cancel the reviews in flight")
	}
}

func TestQuit_PromptGoesAwayWhenWithdrawn(t *testing.T) {
	m := enqueueAll(runsModel(t, 3), "u1")
	m.cursor = 1
	m = update(m, key("q"))
	m = update(m, key("j"))
	if strings.Contains(m.statusMsg, "again") {
		t.Errorf("another key withdraws the quit, so the prompt must go: %q", m.statusMsg)
	}
}

func TestQuit_PromptFitsANarrowTerminal(t *testing.T) {
	m := enqueueAll(runsModel(t, 2), "u1")
	m.termW, m.termH = 50, 30
	m.cursor = 1
	m = update(m, key("q"))
	// A line wider than the terminal wraps there and pushes the view
	// one row past the screen.
	if w := lipgloss.Width(m.View()); w > 50 {
		t.Errorf("widest line is %d cells on a 50-column terminal", w)
	}
}

func TestFooter_SaysWhatQDoes(t *testing.T) {
	m := enqueueAll(runsModel(t, 2), "u1")
	if f := m.renderFooter(); !strings.Contains(f, "cancel review") {
		t.Errorf("on a PR under review q cancels it, the footer must say so:\n%s", f)
	}
	m.cursor = 1
	if f := m.renderFooter(); strings.Contains(f, "cancel review") || !strings.Contains(f, "quit") {
		t.Errorf("on another PR q quits:\n%s", f)
	}
}

// X is the way to stop reviews the cursor cannot reach: a batch as a
// whole, or a PR that left the list after its review started.
func TestCancelAll_StopsEveryReviewIncludingOnesOffTheList(t *testing.T) {
	m := enqueueAll(runsModel(t, 3).WithMaxParallel(2), "u1", "u2", "u3", "https://github.com/o/r/pull/99")
	running := []context.Context{m.runs["u1"].ctx, m.runs["u2"].ctx}

	next, cmd := m.Update(key("X"))
	m = next.(Model)
	if isQuit(cmd) {
		t.Fatal("X must not quit")
	}
	for _, ctx := range running {
		if ctx.Err() == nil {
			t.Error("X must cancel the running reviews")
		}
	}
	if len(m.queue) != 0 || len(m.runs) != 2 {
		t.Errorf("queued reviews must go at once: queue=%v runs=%d", m.queue, len(m.runs))
	}
	if !strings.Contains(m.statusMsg, "4") {
		t.Errorf("status must say how many were cancelled: %q", m.statusMsg)
	}

	// The two that were running end with their cancel error.
	m = update(m, reviewDoneMsg{url: "u1", err: context.Canceled})
	next, cmd = m.Update(reviewDoneMsg{url: "u2", err: context.Canceled})
	m = next.(Model)
	if len(m.runs) != 0 || len(m.results) != 0 || cmd != nil {
		t.Errorf("nothing may be left or started: runs=%d results=%d cmd=%v", len(m.runs), len(m.results), cmd != nil)
	}
}

func TestCancelAll_WorksFromAResultView(t *testing.T) {
	m := enqueueAll(runsModel(t, 2), "u2")
	m.results = map[string]*reviewDoneMsg{"u1": {url: "u1", reviewID: 3}}
	m = update(m, key("X")) // cursor is on u1, whose result is shown
	if !m.runs["u2"].canceled {
		t.Error("X must cancel reviews while a result is on screen")
	}
	if m.results["u1"] == nil {
		t.Error("X must leave finished results alone")
	}
}

func TestCancelAll_WithNothingRunning(t *testing.T) {
	m := update(runsModel(t, 1), key("X"))
	if !strings.Contains(m.statusMsg, "no reviews") {
		t.Errorf("status = %q", m.statusMsg)
	}
}

func TestFooter_QueueLineNamesTheCancelKey(t *testing.T) {
	m := enqueueAll(runsModel(t, 2), "u1")
	if v := m.View(); !strings.Contains(v, "X cancel all") {
		t.Error("the queue line must say how to cancel everything")
	}
}

// Reviews with different models run side by side, so the pane names
// the agent and model of the one under the cursor: the choice made
// when it was queued, whatever is selected now.
func TestRightPane_NamesTheModelOfEachReview(t *testing.T) {
	t.Cleanup(func() { _ = claude.SelectAgent("claude"); claude.SelectModel("default") })
	_ = claude.SelectAgent("claude")
	m := runsModel(t, 2).WithMaxParallel(1)
	claude.SelectModel("haiku")
	m = enqueueAll(m, "u1")
	claude.SelectModel("sonnet")
	m = enqueueAll(m, "u2")
	_ = claude.SelectAgent("cursor")

	if v := m.View(); !strings.Contains(v, "claude · haiku") {
		t.Error("the running review must show the agent and model it was queued with")
	}
	m.cursor = 1
	if v := m.View(); !strings.Contains(v, "claude · sonnet") {
		t.Error("the queued review must show its own agent and model")
	}
}

func TestEnqueue_DropsTheEarlierResultOfThatPR(t *testing.T) {
	m := runsModel(t, 1)
	m.results = map[string]*reviewDoneMsg{"u1": {url: "u1", reviewID: 1}}
	m = enqueueAll(m, "u1")
	if m.results["u1"] != nil {
		t.Error("a re-review must replace the old result, not sit under it")
	}
}

// allTabsLoaded gives the other two tabs a loaded, empty list. A tab
// without a list is still loading, and a PR could be in it.
func allTabsLoaded(m Model) Model {
	m.prsByTab[TabReview] = []github.PR{}
	m.prsByTab[TabMentioned] = []github.PR{}
	return m
}

const offListURL = "https://github.com/o/r/pull/99"

// A result is shown on its PR's row. With the PR in no tab there is no
// row, so the outcome goes to the status line and nothing is stored.
func TestResult_OfAPRInNoTabGoesToTheStatusLine(t *testing.T) {
	m := enqueueAll(allTabsLoaded(runsModel(t, 2)), offListURL)
	m = update(m, reviewDoneMsg{url: offListURL, reviewID: 5})
	if len(m.results) != 0 {
		t.Errorf("a result nothing can show must not be kept: %v", m.results)
	}
	if !strings.Contains(m.statusMsg, "#99") || !strings.Contains(m.statusMsg, "no longer in the list") {
		t.Errorf("status must say what happened to #99: %q", m.statusMsg)
	}
	if !m.reviewed[offListURL] {
		t.Error("the review was posted, so the PR counts as reviewed")
	}

	m = enqueueAll(m, offListURL)
	m = update(m, reviewDoneMsg{url: offListURL, err: context.DeadlineExceeded})
	if len(m.results) != 0 || !strings.Contains(m.statusMsg, "deadline exceeded") {
		t.Errorf("a failure must put its reason in the status line: results=%d status=%q", len(m.results), m.statusMsg)
	}
}

func TestResults_AreDroppedWhenTheirPRLeavesEveryTab(t *testing.T) {
	m := allTabsLoaded(runsModel(t, 3))
	m.prsByTab[TabReview] = []github.PR{{Number: 3, URL: "u3", Repo: "org/repo"}}
	m.results = map[string]*reviewDoneMsg{
		"u2": {url: "u2", reviewID: 2}, // leaves the only tab it was in
		"u3": {url: "u3", reviewID: 3}, // leaves Mine, stays in Review
	}
	m = update(m, prsLoadedMsg{tab: TabMine, prs: []github.PR{{Number: 1, URL: "u1", Repo: "org/repo"}}})
	if m.results["u2"] != nil {
		t.Error("u2 is in no tab any more, its result must go")
	}
	if m.results["u3"] == nil {
		t.Error("u3 is still in the Review tab, its result must stay")
	}
}

// While a tab reloads it has no list. Its PRs are not gone.
func TestResults_SurviveAReloadInProgress(t *testing.T) {
	m := enqueueAll(allTabsLoaded(runsModel(t, 2)), "u1")
	m.results = map[string]*reviewDoneMsg{"u2": {url: "u2", reviewID: 2}}
	m.prsByTab[TabMine] = nil // 'r' was pressed

	m = update(m, reviewDoneMsg{url: "u1", reviewID: 1})
	m = update(m, prsLoadedMsg{tab: TabReview, prs: []github.PR{}})
	if m.results["u1"] == nil || m.results["u2"] == nil {
		t.Errorf("results must wait for the reload to finish: %v", m.results)
	}
}
