package github

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSearchPRs(t *testing.T) {
	writeFakeGH(t)
	abs, _ := filepath.Abs("../../testdata/gh/search-mine.json")
	t.Setenv("FAKE_GH_OUT", abs)

	prs, err := SearchPRs(t.Context(), QueryAuthored)
	if err != nil {
		t.Fatalf("SearchPRs err: %v", err)
	}
	if len(prs) != 2 {
		t.Fatalf("got %d PRs, want 2", len(prs))
	}
	if prs[0].Number != 1234 {
		t.Errorf("prs[0].Number = %d", prs[0].Number)
	}
	if prs[0].Title != "Add caching layer" {
		t.Errorf("prs[0].Title = %q", prs[0].Title)
	}
	if prs[0].Author != "kamil" {
		t.Errorf("prs[0].Author = %q", prs[0].Author)
	}
	if prs[0].Repo != "org/repo" {
		t.Errorf("prs[0].Repo = %q", prs[0].Repo)
	}
	wantReviewers := []PRReviewer{
		{Login: "anna", State: ReviewChangesRequested, Waiting: true},
		{Login: "Backend", Waiting: true},
	}
	if !reflect.DeepEqual(prs[0].Reviewers, wantReviewers) {
		t.Errorf("prs[0].Reviewers = %+v, want %+v", prs[0].Reviewers, wantReviewers)
	}
	// A deleted account comes back as a null author.
	if prs[1].Author != "ghost" {
		t.Errorf("prs[1].Author = %q, want ghost", prs[1].Author)
	}
	if prs[1].Reviewers != nil {
		t.Errorf("prs[1].Reviewers = %+v, want none", prs[1].Reviewers)
	}
}

func TestQuerySearchString(t *testing.T) {
	want := map[Query]string{
		QueryAuthored:        "is:pr is:open author:@me",
		QueryReviewRequested: "is:pr is:open review-requested:@me",
		QueryMentioned:       "is:pr is:open mentions:@me",
	}
	for q, w := range want {
		if got := q.searchString(); got != w {
			t.Errorf("%s: searchString() = %q, want %q", q.Label(), got, w)
		}
	}
}

func TestFetchPRDetail(t *testing.T) {
	writeFakeGH(t)
	abs, _ := filepath.Abs("../../testdata/gh/pr-view.json")
	t.Setenv("FAKE_GH_OUT", abs)

	d, err := FetchPRDetail(t.Context(), "https://github.com/org/repo/pull/1234")
	if err != nil {
		t.Fatalf("FetchPRDetail err: %v", err)
	}
	if d.Body == "" {
		t.Error("Body empty")
	}
	if len(d.Checks) != 2 {
		t.Fatalf("Checks count = %d", len(d.Checks))
	}
	if d.Checks[1].Conclusion != "FAILURE" {
		t.Errorf("Checks[1].Conclusion = %q", d.Checks[1].Conclusion)
	}
}

// The GraphQL query is one of gh's arguments. It must stay out of the
// error text, or it pushes the actual reason off the screen.
func TestSearchPRs_ErrorShowsReasonNotQuery(t *testing.T) {
	writeFakeGH(t)
	t.Setenv("FAKE_GH_EXIT", "1")
	t.Setenv("FAKE_GH_STDERR", "gh: HTTP 401: Bad credentials")

	_, err := SearchPRs(t.Context(), QueryReviewRequested)
	if err == nil {
		t.Fatal("want an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "Bad credentials") {
		t.Errorf("error lost the reason: %q", msg)
	}
	if strings.Contains(msg, "reviewRequests") || len(msg) > 200 {
		t.Errorf("error carries the query (%d chars): %q", len(msg), msg)
	}
}

// One PR the token may not read (an organisation without SAML
// authorisation) comes back as a null node plus an error, and gh exits
// non-zero. The readable PRs must still be listed.
func TestSearchPRs_PartialErrorKeepsReadablePRs(t *testing.T) {
	writeFakeGH(t)
	body := `{"data":{"search":{"nodes":[null,
	  {"number":7,"title":"Readable","url":"https://github.com/org/repo/pull/7",
	   "author":{"login":"anna"},"repository":{"nameWithOwner":"org/repo"},
	   "reviewRequests":{"nodes":[]},"reviews":{"nodes":[]}}]}},
	  "errors":[{"type":"FORBIDDEN","path":["search","nodes",0]}]}`
	out := filepath.Join(t.TempDir(), "partial.json")
	if err := os.WriteFile(out, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_GH_OUT", out)
	t.Setenv("FAKE_GH_EXIT", "1")
	t.Setenv("FAKE_GH_STDERR", "gh: Resource protected by organization SAML enforcement")

	prs, err := SearchPRs(t.Context(), QueryMentioned)
	if err != nil {
		t.Fatalf("partial result must not fail the list: %v", err)
	}
	if len(prs) != 1 || prs[0].Number != 7 {
		t.Fatalf("got %+v, want only PR 7", prs)
	}
}

// The fake gh answers anything, so pin the call itself: one GraphQL
// request carrying the query and the tab's search string.
func TestSearchPRs_CallsGraphQLSearch(t *testing.T) {
	writeFakeGH(t)
	abs, _ := filepath.Abs("../../testdata/gh/search-mine.json")
	t.Setenv("FAKE_GH_OUT", abs)
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_GH_ARGS", argsFile)

	if _, err := SearchPRs(t.Context(), QueryReviewRequested); err != nil {
		t.Fatalf("SearchPRs err: %v", err)
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	want := []string{"api", "graphql", "-f", "query=" + searchQuery, "-f", "q=is:pr is:open review-requested:@me"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("gh args = %q, want %q", got, want)
	}
	for _, field := range []string{"reviewRequests(first: 20)", "reviews(last: 100)", "first: 50"} {
		if !strings.Contains(searchQuery, field) {
			t.Errorf("search query lost %q", field)
		}
	}
}
