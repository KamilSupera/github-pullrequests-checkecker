package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/github"
)

// longResult is a finished review whose rendering is far taller than
// the pane.
func longResult(url string) *reviewDoneMsg {
	res := &reviewDoneMsg{url: url, reviewID: 7, summary: "summary"}
	for i := 0; i < 40; i++ {
		res.comments = append(res.comments, github.ReviewComment{
			Path: fmt.Sprintf("file%d.go", i), Line: i + 1, Body: "body",
		})
	}
	return res
}

// With several results in the list, the cursor has to be able to walk
// past one without the user dismissing it first.
func TestResultView_CursorWalksPastShortResults(t *testing.T) {
	m := runsModel(t, 3)
	m.results = map[string]*reviewDoneMsg{
		"u1": {url: "u1", reviewID: 11},
		"u2": {url: "u2", reviewID: 22},
	}
	m = update(m, key("j"))
	if m.cursor != 1 {
		t.Fatalf("j on a result that fits the pane must move to the next PR, cursor = %d", m.cursor)
	}
	m = update(m, key("j"))
	if m.cursor != 2 {
		t.Fatalf("j must move past the second result too, cursor = %d", m.cursor)
	}
	m = update(m, key("k"))
	m = update(m, key("k"))
	if m.cursor != 0 {
		t.Errorf("k must walk back up, cursor = %d", m.cursor)
	}
	if m.results["u1"] == nil || m.results["u2"] == nil {
		t.Error("walking past results must keep them")
	}
}

func TestResultView_LongResultScrollsThenMovesOn(t *testing.T) {
	m := runsModel(t, 2)
	m.results = map[string]*reviewDoneMsg{"u1": longResult("u1")}

	m = update(m, key("j"))
	if m.cursor != 0 || m.resultOffset != 1 {
		t.Fatalf("j must scroll a long result first: cursor=%d offset=%d", m.cursor, m.resultOffset)
	}
	m = update(m, key("G"))
	m = update(m, key("j"))
	if m.cursor != 1 {
		t.Errorf("j at the end of the result must move to the next PR, cursor = %d", m.cursor)
	}
	if m.resultOffset != 0 {
		t.Errorf("the next PR must start unscrolled, offset = %d", m.resultOffset)
	}
}

func TestResultView_DoesNotSwallowListKeys(t *testing.T) {
	m := runsModel(t, 2)
	m.results = map[string]*reviewDoneMsg{"u1": {url: "u1", reviewID: 11}}

	if got := update(m, key("/")); !got.filtering {
		t.Error("/ must open the filter while a result is shown")
	}
	if got := update(m, tea.KeyMsg{Type: tea.KeyTab}); got.tab == m.tab {
		t.Error("Tab must switch tabs while a result is shown")
	}
}

// The scroll limit has to be worked out for the rows the pane really
// gets. Status, usage and queue lines in the footer take rows away.
func TestResultView_LastLineIsReachable(t *testing.T) {
	for _, withFooterLines := range []bool{false, true} {
		m := runsModel(t, 3)
		m.results = map[string]*reviewDoneMsg{"u1": longResult("u1")}
		if withFooterLines {
			m = enqueueAll(m, "u2")
			m.statusMsg = "review finished: u3"
		}
		m = update(m, key("G"))
		if v := m.View(); !strings.Contains(v, "re-review") {
			t.Errorf("footer lines=%v: G must bring the last row of the result (the key hints) into view", withFooterLines)
		}
	}
}

func TestResultView_PagingDoesNotSkipLines(t *testing.T) {
	m := runsModel(t, 3)
	m.results = map[string]*reviewDoneMsg{"u1": longResult("u1")}
	m = enqueueAll(m, "u2")
	m.statusMsg = "review finished: u3"

	_, _, _, paneH := m.chrome()
	m = update(m, key("J"))
	if visible := paneH - 1; m.resultOffset > visible {
		t.Errorf("one page moved %d lines, but only %d are visible", m.resultOffset, visible)
	}
}
