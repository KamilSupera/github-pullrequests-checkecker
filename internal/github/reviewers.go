package github

// Review states a PRReviewer can carry. The empty state means a review
// is requested and nothing has been submitted.
const (
	ReviewApproved         = "APPROVED"
	ReviewChangesRequested = "CHANGES_REQUESTED"
	ReviewCommented        = "COMMENTED"
	ReviewDismissed        = "DISMISSED" // their verdict was thrown out
)

// PRReviewer is one person or team on a PR's review, with the last
// verdict they gave.
type PRReviewer struct {
	Login string `json:"login"`
	State string `json:"state,omitempty"`
	// Waiting is true while a review is requested from them. Together
	// with a non-empty State it means they were asked to review again.
	Waiting bool `json:"waiting,omitempty"`
}

// reviewEvent is one submitted review, oldest first.
type reviewEvent struct {
	Login string
	State string
}

// buildReviewers folds a PR's review history and its open review
// requests into one entry per reviewer. GitHub's own latestReviews
// drops anyone who has been re-requested, which would hide the verdict
// they already gave, so the history is folded here instead.
//
// The state is the latest APPROVED, CHANGES_REQUESTED or DISMISSED
// review; a comment never replaces one of those. The PR author's thread
// replies arrive as COMMENTED reviews and are skipped.
func buildReviewers(author string, reviews []reviewEvent, requested []string) []PRReviewer {
	var order []string
	seen := map[string]bool{}
	verdict := map[string]string{}
	commented := map[string]bool{}
	waiting := map[string]bool{}
	add := func(login string) {
		if !seen[login] {
			seen[login] = true
			order = append(order, login)
		}
	}
	for _, r := range reviews {
		if r.Login == "" || r.Login == author || r.State == "PENDING" {
			continue
		}
		add(r.Login)
		switch r.State {
		case ReviewApproved, ReviewChangesRequested, ReviewDismissed:
			verdict[r.Login] = r.State
		case ReviewCommented:
			commented[r.Login] = true
		}
	}
	for _, login := range requested {
		if login == "" {
			continue
		}
		add(login)
		waiting[login] = true
	}
	var out []PRReviewer
	for _, login := range order {
		state := verdict[login]
		if state == "" && commented[login] {
			state = ReviewCommented
		}
		out = append(out, PRReviewer{Login: login, State: state, Waiting: waiting[login]})
	}
	return out
}

// searchNode is one PR in the GraphQL search response.
type searchNode struct {
	PR
	ReviewRequests struct {
		Nodes []struct {
			// Null when the token cannot see the reviewer (a private team).
			RequestedReviewer *struct {
				Login string `json:"login"` // User, Bot, Mannequin
				Name  string `json:"name"`  // Team
			} `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	Reviews struct {
		Nodes []struct {
			Author *struct {
				Login string `json:"login"`
			} `json:"author"`
			State string `json:"state"`
		} `json:"nodes"`
	} `json:"reviews"`
}

// toPR flattens the node into a PR with Author, Repo and Reviewers set.
func (n searchNode) toPR() PR {
	pr := n.PR
	pr.Author = pr.AuthorRaw.Login
	if pr.Author == "" {
		pr.Author = "ghost" // GitHub's name for a deleted account
	}
	pr.Repo = pr.RepositoryRaw.NameWithOwner

	var reviews []reviewEvent
	for _, r := range n.Reviews.Nodes {
		if r.Author != nil {
			reviews = append(reviews, reviewEvent{Login: r.Author.Login, State: r.State})
		}
	}
	var requested []string
	for _, r := range n.ReviewRequests.Nodes {
		switch rr := r.RequestedReviewer; {
		case rr == nil:
		case rr.Login != "":
			requested = append(requested, rr.Login)
		default:
			requested = append(requested, rr.Name)
		}
	}
	pr.Reviewers = buildReviewers(pr.Author, reviews, requested)
	return pr
}
