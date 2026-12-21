# PR-list Author and Reviewers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Show the author, every reviewer and each reviewer's last verdict under each PR in the list, letting a PR row span several lines.

**Architecture:** `github.SearchPRs` moves from `gh search prs` to one `gh api graphql` search per tab and fills a new `PR.Reviewers` slice with a pure `buildReviewers` function. `listLines` in the TUI appends wrapped reviewer lines under each PR row and reports the cursor's first and last display line so scrolling keeps the whole block visible.

**Tech Stack:** Go 1.26, Bubble Tea, lipgloss, `gh` CLI (GraphQL through `gh api graphql`).

**Spec:** `docs/superpowers/specs/2026-12-21-list-reviewers-design.md`

## Global Constraints

- Work on `develop` directly. No feature branch, no push.
- No new Go dependencies.
- Every commit compiles (`go build ./...`), passes `go test ./...` and is gofmt-clean (`gofmt -l .` prints nothing), except the commit that adds the failing test in Task 1.
- Commit messages: Conventional Commits, no AI attribution, no emoji.
- Reviewer states are the strings `APPROVED`, `CHANGES_REQUESTED`, `COMMENTED` and `""`.
- Glyphs: `✓` approved (green), `✗` changes requested (red), `✎` commented (cyan), `○` requested with nothing submitted (dim), `↻` suffix when a verdict exists and a review is requested again (yellow).
- Second line of a row: 7-space indent, then `@author → `, then reviewers separated by two spaces. No reviewers: `@author → no reviewers`.
- Search strings: `is:pr is:open author:@me`, `is:pr is:open review-requested:@me`, `is:pr is:open mentions:@me`; `first: 50`; `reviews(last: 100)`; `reviewRequests(first: 20)`.

## Review Focus

- A PR whose author account was deleted (GraphQL `author: null`): the row shows `@ghost` and does not crash. Test in Task 3.
- A requested reviewer the token cannot see (`requestedReviewer: null`) or a team: skipped or shown by team name. Test in Task 3.
- A reviewer who requested changes and then got re-requested: keeps `✗` and gains `↻`. Tests in Task 3 and Task 5.
- A narrow pane: reviewer lines wrap, no rendered line is wider than the pane, and a login longer than the line is truncated. Test in Task 5.
- A PR block taller than the pane: the first line of the cursor's PR stays visible and nothing panics. Test in Task 4.

---

### Task 1: Keep the cursor row visible

`Update` sizes the list with `termH-4`, `View` renders it one or more rows shorter, so the cursor can land behind the scroll indicator.

**Files:**
- Modify: `internal/tui/view.go` (`View`)
- Test: `internal/tui/tui_test.go`

- [ ] **Step 1: Write the failing test** `TestList_CursorRowAlwaysRendered`: a `populatedModel(120, 20)` with 30 PRs in one repo on `TabMine`; send a `tea.WindowSizeMsg{Width: 120, Height: 20}`, then press `j` 29 times through `m.Update`; after every press assert `strings.Contains(m.View(), "❯")`.
- [ ] **Step 2: Run** `go test ./internal/tui -run TestList_CursorRowAlwaysRendered` and expect FAIL.
- [ ] **Step 3: Commit** `test(tui): reproduce the cursor hiding behind the scroll indicator`.
- [ ] **Step 4: Fix** in `View`: right after `m.listH = paneH`, call `m = m.scrollListIntoView()` so the offset is clamped against the height actually rendered.
- [ ] **Step 5: Run** `go test ./internal/tui` and expect PASS.
- [ ] **Step 6: Commit** `fix(tui): scroll the list against the rendered pane height`.

### Task 2: Search through GraphQL

**Files:**
- Modify: `internal/github/pr.go`, `internal/github/pr_test.go`, `testdata/gh/search-mine.json`, `demo/bin/gh`, `demo/fixtures/search-mine.json`, `demo/fixtures/search-review.json`, `demo/fixtures/search-mentioned.json`

**Interfaces:**
- Produces: `func (q Query) searchString() string` (replaces `searchFlags`); `SearchPRs(ctx, q) ([]PR, error)` unchanged for callers.

- [ ] **Step 1:** Reshape `testdata/gh/search-mine.json` to `{"data":{"search":{"nodes":[...]}}}` with the same two PRs plus `repository.nameWithOwner` `org/repo` and `createdAt`. Extend `TestSearchPRs` to assert `prs[0].Repo == "org/repo"`. Add `TestQuerySearchString` with the three exact strings from Global Constraints.
- [ ] **Step 2: Run** `go test ./internal/github` and expect FAIL (parse error, undefined `searchString`).
- [ ] **Step 3: Implement.** `SearchPRs` runs `gh api graphql -f query=<const searchQuery> -f q=<q.searchString()>` and decodes `data.search.nodes` into `[]PR` (the node keys match the existing `PR` JSON tags). The query selects `number title url createdAt updatedAt author{login} repository{nameWithOwner}` inside `... on PullRequest`.
- [ ] **Step 4:** Reshape the three demo fixtures the same way. In `demo/bin/gh`, before the generic `api` branch, answer `gh api graphql ...` by scanning the arguments for `review-requested:` and `mentions:` and falling back to `search-mine.json`.
- [ ] **Step 5: Run** `go test ./...` and `PATH="$PWD/demo/bin:$PATH" gh api graphql -f query=x -f q='is:pr is:open review-requested:@me'`; expect PASS and the review fixture.
- [ ] **Step 6: Commit** `refactor(github): fetch PR lists with one GraphQL search`.

### Task 3: Reviewers on `PR`

**Files:**
- Modify: `internal/github/pr.go`, `testdata/gh/search-mine.json`
- Create: `internal/github/reviewers.go`, `internal/github/reviewers_test.go`

**Interfaces:**
- Produces:
  - `type PRReviewer struct { Login string; State string; Waiting bool }` with JSON tags `login`, `state,omitempty`, `waiting,omitempty`.
  - `const ReviewApproved = "APPROVED"`, `ReviewChangesRequested = "CHANGES_REQUESTED"`, `ReviewCommented = "COMMENTED"`.
  - `PR.Reviewers []PRReviewer` (`json:"reviewers,omitempty"`).
  - `type reviewEvent struct { Login, State string }` and `func buildReviewers(author string, reviews []reviewEvent, requested []string) []PRReviewer`.
  - `PR.Author` is `"ghost"` when GraphQL returns `author: null`.

- [ ] **Step 1: Write failing tests** in `reviewers_test.go`, table-driven `TestBuildReviewers` (author `kamil`):
  - reviews `anna APPROVED` → `[{anna APPROVED false}]`
  - reviews `anna CHANGES_REQUESTED`, `anna COMMENTED` → `[{anna CHANGES_REQUESTED false}]`
  - reviews `anna CHANGES_REQUESTED`, `anna APPROVED` → `[{anna APPROVED false}]`
  - reviews `anna COMMENTED`, `kamil COMMENTED` → `[{anna COMMENTED false}]`
  - reviews `anna APPROVED`, `anna DISMISSED` → `[{anna "" false}]`
  - reviews `anna PENDING` → `nil`
  - reviews `anna CHANGES_REQUESTED`, requested `anna`, `piotr` → `[{anna CHANGES_REQUESTED true} {piotr "" true}]`
  - reviews `piotr COMMENTED`, `anna APPROVED` → order `piotr`, `anna`
  - reviews with an empty login are skipped.
  Extend the fixture and `TestSearchPRs`: PR 1234 gets reviews `anna CHANGES_REQUESTED`, `kamil COMMENTED`, and requests for user `anna`, team `{"__typename":"Team","name":"Backend"}` and `null`; assert `Reviewers == [{anna CHANGES_REQUESTED true} {Backend "" true}]`. PR 1235 gets `"author": null`; assert `Author == "ghost"`.
- [ ] **Step 2: Run** `go test ./internal/github` and expect FAIL.
- [ ] **Step 3: Implement** `buildReviewers` per the spec rules, extend the GraphQL query with `reviewRequests(first:20){nodes{requestedReviewer{__typename ... on User{login} ... on Bot{login} ... on Mannequin{login} ... on Team{name}}}}` and `reviews(last:100){nodes{author{login} state}}`, decode through a private node type that embeds `PR`, and fill `Reviewers`.
- [ ] **Step 4: Run** `go test ./...` and expect PASS.
- [ ] **Step 5: Commit** `feat(github): collect reviewers and their last verdict per PR`.

### Task 4: Scroll by PR block

**Files:**
- Modify: `internal/tui/view.go` (`listLines`, `renderList`), `internal/tui/update.go` (`scrollListIntoView`)
- Test: `internal/tui/tui_test.go`

**Interfaces:**
- Produces: `func (m Model) listLines() (lines []string, cursorStart, cursorEnd int)`; both are display-line indexes, `cursorEnd == cursorStart` until Task 5.
- Produces: `func scrollOffset(offset, start, end, visible int) int`: the smallest move of `offset` that shows `[start, end]` in a window of `visible` lines; when the block is taller than the window, `start` wins. Never negative.

- [ ] **Step 1: Write failing test** `TestScrollOffset`: `(0, 3, 4, 10) → 0`; `(0, 9, 10, 10) → 1`; `(5, 2, 3, 10) → 2`; `(0, 4, 20, 10) → 4`; `(3, 0, 0, 10) → 0`.
- [ ] **Step 2: Run** and expect FAIL (undefined).
- [ ] **Step 3: Implement** `scrollOffset`, change `listLines` to return the range, and have `scrollListIntoView` call `scrollOffset`.
- [ ] **Step 4: Run** `go test ./internal/tui` and expect PASS.
- [ ] **Step 5: Commit** `refactor(tui): scroll the PR list by the cursor's block of lines`.

### Task 5: Author and reviewers under each row

**Files:**
- Modify: `internal/tui/view.go`
- Test: `internal/tui/reviewers_test.go` (new)

**Interfaces:**
- Consumes: `github.PRReviewer`, `PR.Reviewers`, `listLines` range from Task 4.
- Produces: `func reviewerLines(pr github.PR, width int, textStyle lipgloss.Style) []string`: at least one line; every line at most `width` cells wide (measured with `lipgloss.Width`).
- Produces: `func reviewerGlyph(r github.PRReviewer) string`: the styled glyph, with the `↻` suffix when `r.Waiting && r.State != ""`.

- [ ] **Step 1: Write failing tests** (lipgloss renders without colour under `go test`, so compare plain text):
  - `TestReviewerLines_OneLine`: author `jdoe`, reviewers `anna APPROVED`, `msmith CHANGES_REQUESTED waiting`, `piotr COMMENTED`, `kamil "" waiting`, width 80 → exactly `"       @jdoe → ✓ anna  ✗↻ msmith  ✎ piotr  ○ kamil"`.
  - `TestReviewerLines_NoReviewers`: → `"       @jdoe → no reviewers"`.
  - `TestReviewerLines_Wraps`: same four reviewers, width 30 → more than one line, every line `lipgloss.Width <= 30`, continuation lines start with 9 spaces, and all four logins appear.
  - `TestReviewerLines_LongLogin`: one reviewer with a 60-rune login, width 30 → every line `<= 30` wide and ends the login with `…`.
  - `TestListLines_CursorBlock`: one PR with the four reviewers at `termW` 60 → `cursorEnd > cursorStart` and `lines[cursorStart]` contains the title.
  - `TestList_TallBlockKeepsFirstLine`: 3 PRs, each with 12 reviewers, `termW` 44, `termH` 12; after each `j` the view contains `❯`.
- [ ] **Step 2: Run** and expect FAIL.
- [ ] **Step 3: Implement** `reviewerGlyph`, `reviewerLines` (greedy wrap on plain widths, style applied per token) and append its lines in `listLines` after each PR row. The text style follows the row: `colSubtext` for the active and new rows, `dim` for seen rows. Glyph colours are fixed.
- [ ] **Step 4: Run** `go test ./...` and expect PASS.
- [ ] **Step 5: Commit** `feat(tui): show author and reviewers under each PR row`.

### Task 6: Legend for review glyphs

**Files:**
- Modify: `internal/tui/view.go` (`renderLegend`)
- Test: `internal/tui/reviewers_test.go`

- [ ] **Step 1: Write failing test** `TestLegend_ReviewGlyphs`: `renderLegend()` has two lines and the second contains `✓ approved`, `✗ changes`, `✎ comment`, `○ waiting`, `↻ re-requested`. `TestView_NeverExceedsTermHeight` must still pass.
- [ ] **Step 2: Run** and expect FAIL.
- [ ] **Step 3: Implement** the second legend line, prefixed `  reviews: `.
- [ ] **Step 4: Run** `go test ./...` and expect PASS.
- [ ] **Step 5: Commit** `feat(tui): add a legend line for review glyphs`.

### Task 7: Docs and demo data

**Files:**
- Modify: `README.md`, `demo/fixtures/search-mine.json`, `demo/fixtures/search-review.json`, `demo/fixtures/search-mentioned.json`

- [ ] **Step 1:** Add `reviews` and `reviewRequests` to the demo fixtures so the demo shows every glyph at least once.
- [ ] **Step 2:** README: one feature bullet and a "Reviewers" subsection under "List indicators" with the glyph table and the re-request rule.
- [ ] **Step 3: Run** `./demo/demo.sh` (or the app with `demo/bin` on `PATH`) and check the list by eye.
- [ ] **Step 4: Commit** `docs: describe author and reviewer lines in the PR list`.
