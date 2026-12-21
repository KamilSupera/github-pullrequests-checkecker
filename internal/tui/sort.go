package tui

import (
	"cmp"
	"sort"
	"strings"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/cache"
	"github.com/KamilSupera/github-pullrequests-checkecker/internal/github"
)

// sortField is what the PR list is ordered by.
type sortField int

const (
	sortUpdated sortField = iota // last activity
	sortCreated                  // when the PR was opened
	sortNumber                   // PR number
	sortFieldCount
)

// name is the short word used in the footer.
func (f sortField) name() string {
	switch f {
	case sortCreated:
		return "created"
	case sortNumber:
		return "number"
	}
	return "updated"
}

// sortMode is the list order. The zero value is the order the list
// always had: most recently updated first.
type sortMode struct {
	field sortField
	asc   bool
}

// label is the footer form, e.g. "created↓".
func (s sortMode) label() string {
	if s.asc {
		return s.field.name() + "↑"
	}
	return s.field.name() + "↓"
}

// describe is the status-line sentence shown after a change.
func (s sortMode) describe() string {
	what, first := s.field.name()+" date", "newest first"
	if s.asc {
		first = "oldest first"
	}
	if s.field == sortNumber {
		what, first = "PR number", "highest first"
		if s.asc {
			first = "lowest first"
		}
	}
	return "sorted by " + what + ", " + first
}

// sortModeFromPrefs restores the saved order; an unknown field name
// falls back to the default.
func sortModeFromPrefs(p cache.Prefs) sortMode {
	for f := sortUpdated; f < sortFieldCount; f++ {
		if f.name() == p.SortField {
			return sortMode{field: f, asc: p.SortAsc}
		}
	}
	return sortMode{}
}

// remember saves the order so the next launch starts with it.
func (s sortMode) remember() {
	p := cache.LoadPrefs()
	p.SortField, p.SortAsc = s.field.name(), s.asc
	p.Save()
}

// sortPRs orders prs in place. The list is grouped by repo afterwards
// (groupByRepo keeps this order inside each group), so this is the one
// place that decides the order of rows. PRs with equal keys fall back
// to their URL, so the list does not shuffle between refreshes.
func sortPRs(prs []github.PR, mode sortMode) {
	sort.SliceStable(prs, func(i, j int) bool {
		a, b := prs[i], prs[j]
		var c int
		switch mode.field {
		case sortCreated:
			c = strings.Compare(a.CreatedAt, b.CreatedAt)
		case sortNumber:
			c = cmp.Compare(a.Number, b.Number)
		default:
			c = strings.Compare(a.UpdatedAt, b.UpdatedAt)
		}
		if c == 0 {
			return a.URL < b.URL
		}
		if mode.asc {
			return c < 0
		}
		return c > 0
	})
}

// applySort re-orders every tab for m.sortBy and keeps the cursor on
// the PR it was on.
func (m Model) applySort() Model {
	cur, hadCur := m.currentPR()
	for tab, prs := range m.prsByTab {
		if len(prs) == 0 {
			continue // keep nil (still loading) apart from empty
		}
		sorted := append([]github.PR(nil), prs...)
		sortPRs(sorted, m.sortBy)
		m.prsByTab[tab] = sorted
	}
	if hadCur {
		for i, pr := range m.flatGroupedPRs() {
			if pr.URL == cur.URL {
				m.cursor = i
				break
			}
		}
	}
	return m.scrollListIntoView()
}
