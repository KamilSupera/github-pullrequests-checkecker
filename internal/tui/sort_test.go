package tui

import (
	"testing"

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
