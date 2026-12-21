# PR-list author and reviewers: design

**Date:** 2026-12-21
**Status:** approved
**Branch:** `develop` (requested by the owner; no feature branch)

## Goal

Show in the PR list, without opening the detail pane, who wrote each PR, who
reviews it, and what each reviewer last said: approve, request changes, or a
plain comment. A PR row may take more than one line to fit this.

Non-goals: filtering by reviewer, showing review bodies in the list, changing
the detail pane.

Anti-goal: a list that hides a verdict the reviewer already gave. On the
owner's real PRs most reviewers who requested changes get re-requested, and
GitHub then drops their verdict from `latestReviews`.

## Current state

- `github.SearchPRs` (`internal/github/pr.go`) runs `gh search prs --json ...`.
  That command exposes `author` but no reviewers and no reviews.
- `listLines` (`internal/tui/view.go`) renders one line per PR: cursor, 2-char
  state gutter, date, number, title. It returns the cursor's display line.
- `scrollListIntoView` (`internal/tui/update.go`) keeps that single line in
  view. It reads `m.listH`, which `Update` sets to `termH-4`, while `View`
  shrinks the pane further for the header and footer.

## Approaches

1. **One GraphQL search per tab (picked).** `gh api graphql` with a `search`
   query returns author, `reviewRequests` and `reviews` for all PRs of a tab in
   one call. Same number of `gh` processes as today.
2. **`gh search prs` plus `gh pr view` per PR.** No new query language, but up
   to 50 extra calls per tab on every refresh and every watch tick.
3. **Fill reviewers lazily from the detail fetch.** Zero extra calls, but the
   list only shows reviewers for PRs the user already opened, which defeats the
   goal.

## Design

### Data (`internal/github`)

`SearchPRs` keeps its signature and switches to:

```
gh api graphql -f query=<searchQuery> -f q=<search string>
```

Search strings: `is:pr is:open author:@me`, `is:pr is:open review-requested:@me`,
`is:pr is:open mentions:@me`. `first: 50`, as today.

New fields on `PR`:

```go
type PRReviewer struct {
	Login   string `json:"login"`
	State   string `json:"state,omitempty"`   // APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED, or ""
	Waiting bool   `json:"waiting,omitempty"` // a review is currently requested from them
}

Reviewers []PRReviewer `json:"reviewers,omitempty"`
```

Rules for building `Reviewers` from `reviews(last: 100)` and
`reviewRequests(first: 20)`:

- Skip reviews by the PR author (thread replies count as `COMMENTED` reviews)
  and reviews in state `PENDING`.
- Per login, the state is the latest `APPROVED`, `CHANGES_REQUESTED` or
  `DISMISSED` review. A `COMMENTED` review never replaces one of those.
- A login with only `COMMENTED` reviews gets `COMMENTED`.
- Every requested reviewer has `Waiting = true`. Requested and never reviewed
  means an empty state. Teams appear by name; a requested reviewer the token
  cannot see is skipped.
- Order: reviewers in order of their first review, then requested-only ones.

Known limit: a PR with more than 100 reviews loses the oldest ones.

### List rows (`internal/tui`)

```
● acme/payments-api
❯ ✦★ 28 May #88 feat: idempotency keys for the charge endpoint
       @jdoe → ✓ anna  ✗↻ msmith  ✎ piotr  ○ kamil
  ·  29 May #91 fix: crash on empty push payload
       @msmith → ○ kamil  ○ backend-team
```

| glyph | color | meaning |
|-------|-------|---------|
| `✓` | green | approved |
| `✗` | red | requested changes |
| `✎` | cyan | commented only |
| `⊘` | amber | review dismissed, not asked again |
| `○` | dim | review requested, nothing submitted (or dismissed and asked again) |
| `↻` | yellow | suffix: verdict given, review requested again |

- The second line starts with a 7-space indent, then `@author → `.
- A PR with no reviewers shows `@author → no reviewers`.
- Reviewers that do not fit the pane width wrap to further lines, indented
  under the first reviewer. Nothing is truncated except a single login longer
  than the line.
- The cursor still moves one PR at a time. `listLines` returns the first and
  last display line of the cursor's PR, and scrolling keeps the whole block in
  view (the first line wins when the block is taller than the pane).
- Scrolling uses the same pane height as `View`, taken from one shared layout
  helper, so the cursor cannot hide behind the scroll indicator.
- The header gets a second legend line for the review glyphs.

### Demo and fixtures

`testdata/gh/search-mine.json` and `demo/fixtures/search-*.json` move to the
GraphQL response shape and gain reviewers. `demo/bin/gh` answers
`gh api graphql` from those fixtures.

## Left to the builder

Exact styles for the second line on active, new and seen rows; helper names;
test layout.
