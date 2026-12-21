package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/cache"
	"github.com/KamilSupera/github-pullrequests-checkecker/internal/github"
)

func sortFixture() []github.PR {
	return []github.PR{
		{Number: 20, URL: "u20", Repo: "org/a", CreatedAt: "2026-05-01T00:00:00Z", UpdatedAt: "2026-05-09T00:00:00Z"},
		{Number: 30, URL: "u30", Repo: "org/a", CreatedAt: "2026-05-03T00:00:00Z", UpdatedAt: "2026-05-04T00:00:00Z"},
		{Number: 10, URL: "u10", Repo: "org/a", CreatedAt: "2026-05-02T00:00:00Z", UpdatedAt: "2026-05-06T00:00:00Z"},
	}
}

func numbers(prs []github.PR) []int {
	var out []int
	for _, pr := range prs {
		out = append(out, pr.Number)
	}
	return out
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The zero sortMode is what the list always did: most recently updated
// first.
func TestSortPRs_DefaultIsUpdatedNewestFirst(t *testing.T) {
	prs := sortFixture()
	sortPRs(prs, sortMode{})
	if got, want := numbers(prs), []int{20, 10, 30}; !sameInts(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

// groupByRepo keeps the order it is given, so the list order is decided
// in sortPRs alone.
func TestGroupByRepo_KeepsInputOrder(t *testing.T) {
	prs := sortFixture() // deliberately not in updated order
	groups := groupByRepo(prs)
	if len(groups) != 1 {
		t.Fatalf("got %d groups, want 1", len(groups))
	}
	if got, want := numbers(groups[0].prs), []int{20, 30, 10}; !sameInts(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestSortPRs_Modes(t *testing.T) {
	cases := []struct {
		name string
		mode sortMode
		want []int
	}{
		{"updated, newest first", sortMode{field: sortUpdated}, []int{20, 10, 30}},
		{"updated, oldest first", sortMode{field: sortUpdated, asc: true}, []int{30, 10, 20}},
		{"created, newest first", sortMode{field: sortCreated}, []int{30, 10, 20}},
		{"created, oldest first", sortMode{field: sortCreated, asc: true}, []int{20, 10, 30}},
		{"number, highest first", sortMode{field: sortNumber}, []int{30, 20, 10}},
		{"number, lowest first", sortMode{field: sortNumber, asc: true}, []int{10, 20, 30}},
	}
	for _, c := range cases {
		prs := sortFixture()
		sortPRs(prs, c.mode)
		if got := numbers(prs); !sameInts(got, c.want) {
			t.Errorf("%s: order = %v, want %v", c.name, got, c.want)
		}
	}
}

// Equal keys must not make the list shuffle between refreshes.
func TestSortPRs_TiesAreStable(t *testing.T) {
	same := "2026-05-01T00:00:00Z"
	a := []github.PR{{Number: 1, URL: "b", UpdatedAt: same}, {Number: 2, URL: "a", UpdatedAt: same}}
	b := []github.PR{{Number: 2, URL: "a", UpdatedAt: same}, {Number: 1, URL: "b", UpdatedAt: same}}
	sortPRs(a, sortMode{})
	sortPRs(b, sortMode{})
	if !sameInts(numbers(a), numbers(b)) {
		t.Errorf("same PRs in a different input order sorted differently: %v vs %v", numbers(a), numbers(b))
	}
}

func sortModel(t *testing.T) Model {
	t.Helper()
	t.Setenv("PRCHECK_CACHE_DIR", t.TempDir())
	m := populatedModel(120, 30)
	prs := sortFixture()
	sortPRs(prs, sortMode{})
	m.prsByTab = map[Tab][]github.PR{TabMine: prs}
	return m
}

func pressKey(m Model, key rune) Model {
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
	return next.(Model)
}

func TestSortKey_CyclesFields(t *testing.T) {
	m := sortModel(t)
	want := []struct {
		field  sortField
		order  []int
		status string
	}{
		{sortCreated, []int{30, 10, 20}, "sorted by created date, newest first"},
		{sortNumber, []int{30, 20, 10}, "sorted by PR number, highest first"},
		{sortUpdated, []int{20, 10, 30}, "sorted by updated date, newest first"},
	}
	for i, w := range want {
		m = pressKey(m, 'S')
		if m.sortBy.field != w.field {
			t.Fatalf("press %d: field = %v, want %v", i+1, m.sortBy.field, w.field)
		}
		if got := numbers(m.flatGroupedPRs()); !sameInts(got, w.order) {
			t.Errorf("press %d: order = %v, want %v", i+1, got, w.order)
		}
		if m.statusMsg != w.status {
			t.Errorf("press %d: status = %q, want %q", i+1, m.statusMsg, w.status)
		}
	}
}

func TestOrderKey_ReversesDirection(t *testing.T) {
	m := pressKey(sortModel(t), 'O')
	if !m.sortBy.asc {
		t.Fatal("O must switch to ascending")
	}
	if got, want := numbers(m.flatGroupedPRs()), []int{30, 10, 20}; !sameInts(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if m.statusMsg != "sorted by updated date, oldest first" {
		t.Errorf("status = %q", m.statusMsg)
	}
	if m = pressKey(m, 'O'); m.sortBy.asc {
		t.Error("a second O must switch back to descending")
	}
}

func TestSortKey_KeepsCursorOnTheSamePR(t *testing.T) {
	m := sortModel(t)
	m.cursor = 1 // PR 10 under the default order
	m = pressKey(m, 'S')
	if pr, ok := m.currentPR(); !ok || pr.Number != 10 {
		t.Errorf("cursor moved to PR %d, want it to stay on 10", pr.Number)
	}
}

// Sorting applies to every tab, not only the one on screen.
func TestSortKey_ResortsEveryTab(t *testing.T) {
	m := sortModel(t)
	other := sortFixture()
	sortPRs(other, sortMode{})
	m.prsByTab[TabReview] = other
	m = pressKey(m, 'S')
	if got, want := numbers(m.prsByTab[TabReview]), []int{30, 10, 20}; !sameInts(got, want) {
		t.Errorf("review tab order = %v, want %v", got, want)
	}
}

func TestFooter_ShowsSortMode(t *testing.T) {
	m := sortModel(t)
	if f := m.renderFooter(); !strings.Contains(f, "S/O") || !strings.Contains(f, "sort:updated↓") {
		t.Errorf("footer lacks the sort mode: %q", f)
	}
	m = pressKey(pressKey(m, 'S'), 'O')
	if f := m.renderFooter(); !strings.Contains(f, "sort:created↑") {
		t.Errorf("footer = %q, want sort:created↑", f)
	}
}

// A freshly loaded tab follows the chosen order, not the default.
func TestLoadedPRsFollowSortMode(t *testing.T) {
	m := sortModel(t)
	m.loadErr = map[Tab]error{}
	m.seededNotify = map[Tab]bool{}
	m.sortBy = sortMode{field: sortNumber, asc: true}
	next, _ := m.Update(prsLoadedMsg{tab: TabMine, prs: sortFixture()})
	if got, want := numbers(next.(Model).prsByTab[TabMine]), []int{10, 20, 30}; !sameInts(got, want) {
		t.Errorf("order after load = %v, want %v", got, want)
	}
}

func newTestModel() Model {
	return NewModel(nil, nil, nil, nil, nil, nil, nil, 5)
}

func TestSortChoiceIsRemembered(t *testing.T) {
	t.Setenv("PRCHECK_CACHE_DIR", t.TempDir())
	if got := newTestModel().sortBy; got != (sortMode{}) {
		t.Fatalf("first launch sort = %+v, want the default", got)
	}
	m := populatedModel(120, 30)
	m = pressKey(pressKey(m, 'S'), 'O') // created, oldest first

	if got, want := newTestModel().sortBy, (sortMode{field: sortCreated, asc: true}); got != want {
		t.Errorf("sort after restart = %+v, want %+v", got, want)
	}
}

// The cached list is shown before the first refresh; it must already be
// in the remembered order.
func TestCachedListUsesRememberedSort(t *testing.T) {
	t.Setenv("PRCHECK_CACHE_DIR", t.TempDir())
	cache.Save(tabCacheKey(TabMine), sortFixture())
	cache.Prefs{SortField: "number", SortAsc: true}.Save()

	if got, want := numbers(newTestModel().prsByTab[TabMine]), []int{10, 20, 30}; !sameInts(got, want) {
		t.Errorf("cached list order = %v, want %v", got, want)
	}
}

func TestUnknownSavedSortFallsBackToDefault(t *testing.T) {
	t.Setenv("PRCHECK_CACHE_DIR", t.TempDir())
	cache.Prefs{SortField: "stars"}.Save()
	if got := newTestModel().sortBy; got != (sortMode{}) {
		t.Errorf("sort = %+v, want the default", got)
	}
}
