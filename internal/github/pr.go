package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

type Query int

const (
	QueryAuthored Query = iota
	QueryReviewRequested
	QueryMentioned
)

// searchString returns the GitHub search qualifiers for this query.
func (q Query) searchString() string {
	switch q {
	case QueryAuthored:
		return "is:pr is:open author:@me"
	case QueryReviewRequested:
		return "is:pr is:open review-requested:@me"
	case QueryMentioned:
		return "is:pr is:open mentions:@me"
	}
	return ""
}

func (q Query) Label() string {
	switch q {
	case QueryAuthored:
		return "Mine"
	case QueryReviewRequested:
		return "Review"
	case QueryMentioned:
		return "Mentioned"
	}
	return "?"
}

type PR struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Author      string
	HeadRefName string `json:"headRefName"`
	BaseRefName string `json:"baseRefName"`
	UpdatedAt   string `json:"updatedAt"`
	CreatedAt   string `json:"createdAt"`
	Repo        string // populated from RepositoryRaw.NameWithOwner
	// Reviewers is filled by SearchPRs only; PRDetail carries the raw
	// reviews and review requests instead.
	Reviewers []PRReviewer `json:"reviewers,omitempty"`

	AuthorRaw struct {
		Login string `json:"login"`
	} `json:"author"`
	RepositoryRaw struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
}

type Check struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

type PRDetail struct {
	PR
	Body             string          `json:"body"`
	Checks           []Check         `json:"statusCheckRollup"`
	Comments         []Comment       `json:"comments"`
	Reviews          []Review        `json:"reviews"`
	State            string          `json:"state"` // OPEN, CLOSED, MERGED
	IsDraft          bool            `json:"isDraft"`
	ReviewDecision   string          `json:"reviewDecision"` // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED, ""
	MergeStateStatus string          `json:"mergeStateStatus"`
	Mergeable        string          `json:"mergeable"` // MERGEABLE, CONFLICTING, UNKNOWN
	Labels           []Label         `json:"labels"`
	Assignees        []User          `json:"assignees"`
	ReviewRequests   []User          `json:"reviewRequests"`
	UpdatedAt        string          `json:"updatedAt"`
	ChangedFiles     int             `json:"changedFiles"`
	Additions        int             `json:"additions"`
	Deletions        int             `json:"deletions"`
	Inline           []InlineComment `json:"-"`
}

type Label struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type User struct {
	Login string `json:"login"`
}

type Comment struct {
	AuthorRaw struct {
		Login string `json:"login"`
	} `json:"author"`
	Body      string `json:"body"`
	CreatedAt string `json:"createdAt"`
}

func (c Comment) Author() string { return c.AuthorRaw.Login }

type Review struct {
	AuthorRaw struct {
		Login string `json:"login"`
	} `json:"author"`
	Body        string `json:"body"`
	State       string `json:"state"` // APPROVED, CHANGES_REQUESTED, COMMENTED, PENDING
	SubmittedAt string `json:"submittedAt"`
}

func (r Review) Author() string { return r.AuthorRaw.Login }

// InlineComment is a per-line review comment fetched via `gh api`.
type InlineComment struct {
	ID        int64  `json:"id"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	User      struct {
		Login string `json:"login"`
	} `json:"user"`
}

func runGH(ctx context.Context, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("gh %v: %w (stderr: %s)", args, err, stderr.String())
	}
	return stdout.Bytes(), nil
}

// searchQuery lists the PRs matching a search string. `gh search prs`
// cannot return reviewers, so the list goes through GraphQL instead.
const searchQuery = `query($q: String!) {
  search(query: $q, type: ISSUE, first: 50) {
    nodes {
      ... on PullRequest {
        number
        title
        url
        createdAt
        updatedAt
        author { login }
        repository { nameWithOwner }
        reviewRequests(first: 20) {
          nodes {
            requestedReviewer {
              __typename
              ... on User { login }
              ... on Bot { login }
              ... on Mannequin { login }
              ... on Team { name }
            }
          }
        }
        reviews(last: 100) {
          nodes {
            author { login }
            state
          }
        }
      }
    }
  }
}`

func SearchPRs(ctx context.Context, q Query) ([]PR, error) {
	// Not runGH: its error lists every argument, and the query would
	// bury the reason. It also drops stdout, which is needed below.
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "gh", "api", "graphql",
		"-f", "query="+searchQuery,
		"-f", "q="+q.searchString(),
	)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if runErr != nil {
		runErr = fmt.Errorf("gh api graphql (search %q): %w (stderr: %s)",
			q.searchString(), runErr, strings.TrimSpace(stderr.String()))
	}

	var resp struct {
		Data *struct {
			Search *struct {
				Nodes []searchNode `json:"nodes"`
			} `json:"search"`
		} `json:"data"`
	}
	parseErr := json.Unmarshal(stdout.Bytes(), &resp)
	hasData := parseErr == nil && resp.Data != nil && resp.Data.Search != nil
	// gh exits non-zero when the response carries any error, even if
	// only one PR was unreadable (an organisation the token is not
	// SAML-authorised for). Keep the PRs GitHub did return.
	if runErr != nil && !hasData {
		return nil, runErr
	}
	if parseErr != nil {
		return nil, fmt.Errorf("parse gh search: %w", parseErr)
	}
	if !hasData {
		return nil, nil
	}
	prs := make([]PR, 0, len(resp.Data.Search.Nodes))
	for _, n := range resp.Data.Search.Nodes {
		if n.URL == "" { // null node: a PR the token may not read
			continue
		}
		prs = append(prs, n.toPR())
	}
	return prs, nil
}

func FetchPRDetail(ctx context.Context, url string) (*PRDetail, error) {
	out, err := runGH(ctx,
		"pr", "view", url,
		"--json", "number,title,url,body,headRefName,baseRefName,author,statusCheckRollup,comments,reviews,state,isDraft,reviewDecision,mergeStateStatus,mergeable,labels,assignees,reviewRequests,updatedAt,changedFiles,additions,deletions",
	)
	if err != nil {
		return nil, err
	}
	var d PRDetail
	if err := json.Unmarshal(out, &d); err != nil {
		return nil, fmt.Errorf("parse gh pr view: %w", err)
	}
	d.Author = d.AuthorRaw.Login

	// Best-effort inline review comments via gh api. If it fails we
	// still return the detail; inline comments aren't critical.
	if inline, err := fetchInlineComments(ctx, url); err == nil {
		// Inline comments are attached as synthetic top-level "comments"
		// in the detail. They render below the discussion section.
		d.Inline = inline
	}
	return &d, nil
}

func fetchInlineComments(ctx context.Context, prURL string) ([]InlineComment, error) {
	owner, repo, num, err := parseRepoFromURL(prURL)
	if err != nil {
		return nil, err
	}
	out, err := runGH(ctx, "api", fmt.Sprintf("repos/%s/%s/pulls/%s/comments?per_page=100", owner, repo, num))
	if err != nil {
		return nil, err
	}
	var c []InlineComment
	if err := json.Unmarshal(out, &c); err != nil {
		return nil, fmt.Errorf("parse inline comments: %w", err)
	}
	return c, nil
}

func FetchDiff(ctx context.Context, url string) (string, error) {
	out, err := runGH(ctx, "pr", "diff", url)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// FetchChecks returns the formatted output of `gh pr checks <url>`,
// listing every CI check on the PR with status + link. `gh pr checks`
// exits non-zero when any check failed, but the listing is still on
// stdout — so we keep stdout regardless of exit code.
func FetchChecks(ctx context.Context, url string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "gh", "pr", "checks", url)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	_ = cmd.Run()
	if stdout.Len() == 0 {
		return "", fmt.Errorf("gh pr checks: %s", strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// CLIClient and Reviewer are thin adapters that satisfy the pipeline
// interfaces by delegating to the package-level functions.

type CLIClient struct{}

func (CLIClient) FetchDiff(ctx context.Context, url string) (string, error) {
	return FetchDiff(ctx, url)
}
func (CLIClient) FetchPRDetail(ctx context.Context, url string) (*PRDetail, error) {
	return FetchPRDetail(ctx, url)
}

type Reviewer struct{}

func (Reviewer) PostPendingReview(ctx context.Context, prURL, summary string, c []ReviewComment) (int64, error) {
	return PostPendingReview(ctx, prURL, summary, c)
}
