package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/claude"
	"github.com/KamilSupera/github-pullrequests-checkecker/internal/github"
	"github.com/KamilSupera/github-pullrequests-checkecker/internal/pipeline"
)

// Messages flow from goroutines into the Bubble Tea Update function.

type prsLoadedMsg struct {
	tab Tab
	prs []github.PR
	err error
}

type prDetailMsg struct {
	url    string
	detail *github.PRDetail
	err    error
}

type progressMsg struct {
	url    string // the PR whose review this event belongs to
	step   string
	status string
	note   string
	err    error
}

type reviewDoneMsg struct {
	url      string
	reviewID int64
	summary  string
	aspects  []claude.Aspect
	comments []github.ReviewComment
	err      error
}

type diffLoadedMsg struct {
	url  string
	diff string
	err  error
}

type checksLoadedMsg struct {
	url    string
	checks string
	err    error
}

type quickReviewDoneMsg struct {
	url   string
	event string // APPROVE etc.
	id    int64
	err   error
}

// watchTickMsg fires on the watch-mode timer. gen guards against stale
// ticker loops surviving a watch off/on toggle.
type watchTickMsg struct{ gen int }

type Tab int

const (
	TabMine Tab = iota
	TabReview
	TabMentioned
)

func (t Tab) Label() string {
	switch t {
	case TabMine:
		return "Mine"
	case TabReview:
		return "Review"
	case TabMentioned:
		return "Mentioned"
	}
	return "?"
}

// ProgressFromEvent constructs the public progress message used by
// the main package to stream live pipeline events for the review of
// prURL.
func ProgressFromEvent(prURL string, e pipeline.Event) tea.Msg {
	return progressMsg{url: prURL, step: e.Step, status: e.Status, note: e.Note, err: e.Err}
}
