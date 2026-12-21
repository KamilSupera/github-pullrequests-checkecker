package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/github"
)

func fourReviewers() []github.PRReviewer {
	return []github.PRReviewer{
		{Login: "anna", State: github.ReviewApproved},
		{Login: "msmith", State: github.ReviewChangesRequested, Waiting: true},
		{Login: "piotr", State: github.ReviewCommented},
		{Login: "kamil", Waiting: true},
	}
}

func TestReviewerLines_OneLine(t *testing.T) {
	pr := github.PR{Author: "jdoe", Reviewers: fourReviewers()}
	got := reviewerLines(pr, 80, lipgloss.NewStyle())
	want := []string{"       @jdoe → ✓ anna  ✗↻ msmith  ✎ piotr  ○ kamil"}
	if len(got) != 1 || got[0] != want[0] {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestReviewerLines_NoReviewers(t *testing.T) {
	got := reviewerLines(github.PR{Author: "jdoe"}, 80, lipgloss.NewStyle())
	if len(got) != 1 || got[0] != "       @jdoe → no reviewers" {
		t.Errorf("got %q", got)
	}
}

func TestReviewerLines_Wraps(t *testing.T) {
	pr := github.PR{Author: "jdoe", Reviewers: fourReviewers()}
	got := reviewerLines(pr, 30, lipgloss.NewStyle())
	if len(got) < 2 {
		t.Fatalf("want wrapped lines, got %q", got)
	}
	for i, l := range got {
		if w := lipgloss.Width(l); w > 30 {
			t.Errorf("line %d is %d cells wide, limit 30: %q", i, w, l)
		}
		if i > 0 && (!strings.HasPrefix(l, strings.Repeat(" ", 9)) || strings.HasPrefix(l, strings.Repeat(" ", 10))) {
			t.Errorf("continuation line %d must be indented by 9 spaces: %q", i, l)
		}
	}
	all := strings.Join(got, "\n")
	for _, login := range []string{"anna", "msmith", "piotr", "kamil"} {
		if !strings.Contains(all, login) {
			t.Errorf("%s missing from %q", login, got)
		}
	}
}

func TestReviewerLines_LongLogin(t *testing.T) {
	long := strings.Repeat("x", 60)
	pr := github.PR{Author: "jdoe", Reviewers: []github.PRReviewer{{Login: long, State: github.ReviewApproved}}}
	got := reviewerLines(pr, 30, lipgloss.NewStyle())
	for i, l := range got {
		if w := lipgloss.Width(l); w > 30 {
			t.Errorf("line %d is %d cells wide, limit 30: %q", i, w, l)
		}
	}
	if all := strings.Join(got, "\n"); !strings.Contains(all, "xxx…") || strings.Contains(all, long) {
		t.Errorf("long login must be truncated with an ellipsis: %q", got)
	}
}

func TestListLines_CursorBlock(t *testing.T) {
	m := Model{termW: 60, termH: 30}
	m.prsByTab = map[Tab][]github.PR{TabMine: {
		{Number: 1, Title: "Caching", URL: "u1", Repo: "org/repo", Author: "jdoe", Reviewers: fourReviewers()},
		{Number: 2, Title: "Other", URL: "u2", Repo: "org/repo", Author: "jdoe"},
	}}
	lines, start, end := m.listLines()
	if end <= start {
		t.Fatalf("cursor block = %d..%d, want more than one line", start, end)
	}
	if !strings.Contains(lines[start], "Caching") {
		t.Errorf("first cursor line = %q, want the title row", lines[start])
	}
	if !strings.Contains(lines[end], "kamil") {
		t.Errorf("last cursor line = %q, want the last reviewer", lines[end])
	}
	if !strings.Contains(lines[end+1], "Other") {
		t.Errorf("line after the block = %q, want the next PR", lines[end+1])
	}
}

// A PR whose reviewer lines do not fit the pane must still show its
// first line, and moving through such PRs must not panic.
func TestList_TallBlockKeepsFirstLine(t *testing.T) {
	var many []github.PRReviewer
	for i := 0; i < 12; i++ {
		many = append(many, github.PRReviewer{Login: "reviewer-" + string(rune('a'+i)), Waiting: true})
	}
	m := populatedModel(60, 18)
	m.prsByTab = map[Tab][]github.PR{TabMine: {
		{Number: 1, Title: "One", URL: "u1", Repo: "org/repo", Author: "jdoe", Reviewers: many},
		{Number: 2, Title: "Two", URL: "u2", Repo: "org/repo", Author: "jdoe", Reviewers: many},
		{Number: 3, Title: "Three", URL: "u3", Repo: "org/repo", Author: "jdoe", Reviewers: many},
	}}
	next, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 18})
	m = next.(Model)
	if lines, start, end := m.listLines(); end-start+1 <= m.listH {
		t.Fatalf("setup: the PR block (%d of %d lines) must be taller than the pane (%d rows)", end-start+1, len(lines), m.listH)
	}
	for i, title := range []string{"Two", "Three"} {
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
		m = next.(Model)
		if h := lipgloss.Height(m.View()); h > 18 {
			t.Fatalf("after %d x j: view is %d rows tall, terminal has 18", i+1, h)
		}
		found := false
		for _, l := range strings.Split(m.View(), "\n") {
			if strings.Contains(l, "❯") && strings.Contains(l, title) {
				found = true
			}
		}
		if !found {
			t.Fatalf("after %d x j: cursor row for %q is not rendered", i+1, title)
		}
	}
}

func TestReviewerLines_LongAuthor(t *testing.T) {
	pr := github.PR{Author: strings.Repeat("a", 60), Reviewers: fourReviewers()}
	for i, l := range reviewerLines(pr, 30, lipgloss.NewStyle()) {
		if w := lipgloss.Width(l); w > 30 {
			t.Errorf("line %d is %d cells wide, limit 30: %q", i, w, l)
		}
	}
}

func TestLegend_ReviewGlyphs(t *testing.T) {
	lines := strings.Split(Model{}.renderLegend(), "\n")
	if len(lines) != 2 {
		t.Fatalf("legend has %d lines, want 2", len(lines))
	}
	for _, want := range []string{"reviews:", "✓ approved", "✗ changes", "✎ comment", "⊘ dismissed", "○ waiting", "↻ re-asked"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("legend line 2 = %q, missing %q", lines[1], want)
		}
	}
	if w := lipgloss.Width(lines[1]); w > 80 {
		t.Errorf("legend line 2 is %d cells wide, must fit an 80-column terminal", w)
	}
}

// The legend is wider than a narrow terminal; it must be clipped, or
// the terminal wraps it and pushes the layout down a row.
func TestLegend_ClippedToTerminalWidth(t *testing.T) {
	for i, l := range strings.Split(Model{termW: 40}.renderLegend(), "\n") {
		if w := lipgloss.Width(l); w > 40 {
			t.Errorf("legend line %d is %d cells wide, terminal is 40", i, w)
		}
	}
}

// Update and View must agree on the list height. If they do not, the
// window jumps when the cursor turns around at the bottom of the list.
func TestList_WindowHoldsWhenCursorTurnsAround(t *testing.T) {
	m := populatedModel(120, 20)
	var prs []github.PR
	for i := 1; i <= 30; i++ {
		prs = append(prs, github.PR{Number: i, Title: "PR", URL: "u" + string(rune('A'+i)), Repo: "org/repo", Author: "jdoe"})
	}
	m.prsByTab = map[Tab][]github.PR{TabMine: prs}
	press := func(key rune) {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
		m = next.(Model)
	}
	firstListRow := func() string {
		for _, l := range strings.Split(m.View(), "\n") {
			if strings.HasPrefix(l, "│") {
				// Left pane only; the detail pane follows the cursor.
				return strings.SplitN(l, "││", 2)[0]
			}
		}
		t.Fatal("no list row in the view")
		return ""
	}
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
	m = next.(Model)
	for i := 0; i < 29; i++ {
		press('j')
	}
	before := firstListRow()
	press('k')
	if after := firstListRow(); after != before {
		t.Errorf("window moved on the first k:\nbefore %q\nafter  %q", before, after)
	}
}

func TestReviewerLines_NoReviewersFitsNarrowPane(t *testing.T) {
	for i, l := range reviewerLines(github.PR{Author: "a"}, 19, lipgloss.NewStyle()) {
		if w := lipgloss.Width(l); w > 19 {
			t.Errorf("line %d is %d cells wide, limit 19: %q", i, w, l)
		}
	}
}

// Wide characters take two terminal cells; truncate must budget cells,
// not runes, or the row overflows the pane.
func TestTruncate_CountsCells(t *testing.T) {
	if got := truncate("日本語日本語", 5); got != "日本…" {
		t.Errorf("truncate = %q (%d cells), want %q", got, lipgloss.Width(got), "日本…")
	}
	if got := truncate("日本", 4); got != "日本" {
		t.Errorf("a string that fits must come back unchanged, got %q", got)
	}
}

func TestReviewerLines_WideTeamName(t *testing.T) {
	team := strings.Repeat("開発", 20) // 40 runes, 80 cells
	pr := github.PR{Author: "jdoe", Reviewers: []github.PRReviewer{{Login: team, Waiting: true}}}
	for i, l := range reviewerLines(pr, 30, lipgloss.NewStyle()) {
		if w := lipgloss.Width(l); w > 30 {
			t.Errorf("line %d is %d cells wide, limit 30: %q", i, w, l)
		}
	}
}

// A dismissed verdict is not "waiting": nobody asked them again. Once
// they are re-requested the row is a plain open request.
func TestReviewerLines_Dismissed(t *testing.T) {
	pr := github.PR{Author: "jdoe", Reviewers: []github.PRReviewer{
		{Login: "anna", State: github.ReviewDismissed},
		{Login: "piotr", State: github.ReviewDismissed, Waiting: true},
	}}
	got := reviewerLines(pr, 80, lipgloss.NewStyle())
	if len(got) != 1 || got[0] != "       @jdoe → ⊘ anna  ○ piotr" {
		t.Errorf("got %q", got)
	}
}

// The legend is help text. On a short terminal it gives up its rows
// before the panes lose theirs: the review line first, then the gutter
// line.
func TestView_LegendYieldsOnShortTerminal(t *testing.T) {
	cases := []struct {
		termH               int
		wantGutter, wantRev bool
	}{
		{15, true, true},
		{14, true, false},
		{13, false, false},
	}
	for _, c := range cases {
		view := populatedModel(80, c.termH).View()
		if h := lipgloss.Height(view); h > c.termH {
			t.Errorf("80x%d: view is %d rows tall", c.termH, h)
		}
		if got := strings.Contains(view, "✦ new"); got != c.wantGutter {
			t.Errorf("80x%d: gutter legend shown = %v, want %v", c.termH, got, c.wantGutter)
		}
		if got := strings.Contains(view, "reviews:"); got != c.wantRev {
			t.Errorf("80x%d: review legend shown = %v, want %v", c.termH, got, c.wantRev)
		}
	}
}
