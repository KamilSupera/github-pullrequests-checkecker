package tui

import (
	"sort"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/github"
)

// sortField is what the PR list is ordered by.
type sortField int

const (
	sortUpdated sortField = iota // last activity
)

// sortMode is the list order. The zero value is the order the list
// always had: most recently updated first.
type sortMode struct {
	field sortField
}

// sortPRs orders prs in place. The list is grouped by repo afterwards
// (groupByRepo keeps this order inside each group), so this is the one
// place that decides the order of rows.
func sortPRs(prs []github.PR, mode sortMode) {
	sort.SliceStable(prs, func(i, j int) bool {
		return prs[i].UpdatedAt > prs[j].UpdatedAt
	})
}
