package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/cache"
	"github.com/KamilSupera/github-pullrequests-checkecker/internal/claude"
	"github.com/KamilSupera/github-pullrequests-checkecker/internal/pipeline"
)

// tickCmd schedules the next watch-mode refresh. gen is the generation
// this tick belongs to; the handler drops ticks whose gen is stale.
func tickCmd(gen, min int) tea.Cmd {
	return tea.Tick(time.Duration(min)*time.Minute, func(time.Time) tea.Msg {
		return watchTickMsg{gen: gen}
	})
}

// notifyChanges fires desktop notifications for detected PR changes.
// A new URL in the Review tab means a review was (re-)requested. More
// than three changes collapse into a single summary to avoid a storm.
func notifyChanges(tab Tab, changes []cache.Change) {
	if len(changes) == 0 {
		return
	}
	if len(changes) > 3 {
		cache.Notify(
			fmt.Sprintf("prcheck — %s", tab.Label()),
			fmt.Sprintf("%d PRs changed", len(changes)),
		)
		return
	}
	for _, c := range changes {
		var title string
		switch {
		case c.IsNew && tab == TabReview:
			title = "Review requested"
		case c.IsNew:
			title = "New PR"
		default:
			title = "Updated"
		}
		cache.Notify(title, fmt.Sprintf("%s#%d %s", c.PR.Repo, c.PR.Number, c.PR.Title))
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.termW = msg.Width
		m.termH = msg.Height
		paneW, paneH := paneInnerSize(msg.Width, msg.Height)
		m.diffVP.Width = paneW
		m.diffVP.Height = paneH
		m.checksVP.Width = paneW
		m.checksVP.Height = paneH
		m.statsVP.Width = paneW * 2
		m.statsVP.Height = paneH
		m.listH = paneH
		// Detail box gets ~60% of the right column; the rest is comments.
		detailH := paneH * 6 / 10
		if detailH < 10 {
			detailH = 10
		}
		ch := paneH - 2 - detailH
		if ch < 4 {
			ch = 4
		}
		m.commentsH = ch
		m.detailH = detailH
		m.resultH = paneH
		m = m.scrollListIntoView()
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)

	case diffLoadedMsg:
		delete(m.loadingDiff, msg.url)
		if msg.err == nil {
			colored := colorizeDiff(msg.diff)
			m.diffs[msg.url] = colored
			if m.viewingDiff {
				m.diffVP.SetContent(colored)
				m.diffVP.GotoTop()
			}
		}
		return m, nil

	case quickReviewDoneMsg:
		if msg.err != nil {
			m.statusMsg = "quick-review failed: " + msg.err.Error()
		} else {
			m.statusMsg = fmt.Sprintf("%s posted as review #%d", msg.event, msg.id)
		}
		return m, nil

	case checksLoadedMsg:
		if msg.err == nil {
			m.checks[msg.url] = msg.checks
			if m.viewingChecks {
				m.checksVP.SetContent(msg.checks)
				m.checksVP.GotoTop()
			}
		} else if m.viewingChecks {
			m.checksVP.SetContent(errStyle.Render("checks failed: ") + msg.err.Error())
		}
		return m, nil

	case prsLoadedMsg:
		if msg.err != nil {
			m.loadErr[msg.tab] = msg.err
		} else {
			// Compute deltas vs the on-disk snapshot (the previous load,
			// saved below) then fire desktop notifications if
			// PRCHECK_NOTIFY=1. Disk, not m.prsByTab, because the manual
			// 'r' refresh nils the in-memory list before reloading — that
			// would make every PR look new. The first live load per tab
			// only seeds the baseline (no burst).
			if os.Getenv("PRCHECK_NOTIFY") == "1" {
				if !m.seededNotify[msg.tab] {
					m.seededNotify[msg.tab] = true
				} else {
					old := cache.Load(tabCacheKey(msg.tab))
					notifyChanges(msg.tab, cache.DetectChanges(old, msg.prs))
				}
			}
			sortPRs(msg.prs, m.sortBy)
			m.prsByTab[msg.tab] = msg.prs
			cache.Save(tabCacheKey(msg.tab), msg.prs)
			m = m.pruneResults()
		}
		m = m.scrollListIntoView()
		return m, nil

	case watchTickMsg:
		// Drop stale ticks (watch was toggled off, or a newer loop
		// superseded this one). Otherwise refresh all tabs and
		// reschedule. Does NOT nil the lists, so no blank-flash.
		if msg.gen != m.watchGen || !m.watching {
			return m, nil
		}
		return m, tea.Batch(
			m.loadTab(TabMine),
			m.loadTab(TabReview),
			m.loadTab(TabMentioned),
			tickCmd(m.watchGen, m.watchMin),
		)

	case prDetailMsg:
		delete(m.loadingDetail, msg.url)
		if msg.err == nil {
			m.details[msg.url] = msg.detail
			m.commentsOffset = 0
			m.detailOffset = 0
		}
		return m, nil

	case progressMsg:
		if run := m.runs[msg.url]; run != nil {
			run.addStep(stepRec{step: msg.step, status: msg.status, note: msg.note, err: msg.err})
		}
		return m, nil

	case reviewDoneMsg:
		run := m.runs[msg.url]
		delete(m.runs, msg.url)
		if run != nil && run.canceled && msg.err != nil {
			// The user cancelled it: its error is not a result. The
			// slot it held is free now. A run that finished anyway
			// posted its review, so that one is handled as a result.
			m.statusMsg = "review cancelled: " + prLabel(msg.url)
			return m.startQueued()
		}
		if m.results == nil {
			m.results = map[string]*reviewDoneMsg{}
		}
		switch cur, ok := m.currentPR(); {
		case m.unreachable(msg.url):
			// No row can show this result (the PR was merged or closed
			// meanwhile), so the status line carries the outcome.
			m.statusMsg = fmt.Sprintf("review posted for %s, which is no longer in the list", prLabel(msg.url))
			if msg.err != nil {
				m.statusMsg = fmt.Sprintf("review failed for %s (no longer in the list): %v", prLabel(msg.url), msg.err)
			}
		case !ok || cur.URL != msg.url:
			// The result pane only shows for the PR under the cursor,
			// so say that something finished elsewhere.
			m.results[msg.url] = &msg
			m.statusMsg = "review finished: " + prLabel(msg.url)
			if msg.err != nil {
				m.statusMsg = "review failed: " + prLabel(msg.url)
			}
		default:
			m.results[msg.url] = &msg
		}
		if msg.err == nil && msg.reviewID != 0 {
			cache.AppendHistory(cache.HistoryEntry{
				When:     time.Now(),
				PRURL:    msg.url,
				ReviewID: msg.reviewID,
				Summary:  msg.summary,
				Comments: len(msg.comments),
			})
			if m.reviewed == nil {
				m.reviewed = map[string]bool{}
			}
			m.reviewed[msg.url] = true
		}
		return m.startQueued()

	}

	// pass through to spinner
	var cmd tea.Cmd
	m.spinner, cmd = m.spinner.Update(msg)
	return m, cmd
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if m.quitArmed && key != "q" && key != "ctrl+c" {
		// Any other key withdraws a pending quit, and its prompt.
		m.quitArmed = false
		m.statusMsg = ""
	}

	// Filter input mode captures most keystrokes for typing the query.
	if m.filtering {
		switch key {
		case "esc":
			m.filtering = false
			m.filter = ""
			m.cursor = 0
			return m, nil
		case "enter":
			m.filtering = false
			return m, nil
		case "backspace":
			if len(m.filter) > 0 {
				r := []rune(m.filter)
				m.filter = string(r[:len(r)-1])
				m.cursor = 0
			}
			return m, nil
		case "ctrl+u":
			m.filter = ""
			m.cursor = 0
			return m, nil
		default:
			if (msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace) && !msg.Alt {
				m.filter += string(msg.Runes)
				m.cursor = 0
			}
			return m, nil
		}
	}

	// When viewing a diff, j/k/pgup/pgdn scroll the viewport;
	// d or esc returns to the detail pane.
	if m.viewingDiff {
		switch key {
		case "d", "esc":
			m.viewingDiff = false
			return m, nil
		case "q", "ctrl+c":
			return m.tryQuit(key)
		case "n":
			if pr, ok := m.currentPR(); ok {
				if diff, cached := m.diffs[pr.URL]; cached {
					boundaries := fileBoundaries(diff)
					cur := m.diffVP.YOffset
					for _, b := range boundaries {
						if b > cur {
							m.diffVP.SetYOffset(b)
							return m, nil
						}
					}
				}
			}
			return m, nil
		case "p":
			if pr, ok := m.currentPR(); ok {
				if diff, cached := m.diffs[pr.URL]; cached {
					boundaries := fileBoundaries(diff)
					cur := m.diffVP.YOffset
					target := 0
					for _, b := range boundaries {
						if b < cur {
							target = b
						} else {
							break
						}
					}
					m.diffVP.SetYOffset(target)
				}
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.diffVP, cmd = m.diffVP.Update(msg)
		return m, cmd
	}

	if m.viewingChecks {
		switch key {
		case "c", "esc":
			m.viewingChecks = false
			return m, nil
		case "q", "ctrl+c":
			return m.tryQuit(key)
		}
		var cmd tea.Cmd
		m.checksVP, cmd = m.checksVP.Update(msg)
		return m, cmd
	}

	if m.viewingStats {
		switch key {
		case "s", "esc":
			m.viewingStats = false
			return m, nil
		case "q", "ctrl+c":
			return m.tryQuit(key)
		}
		var cmd tea.Cmd
		m.statsVP, cmd = m.statsVP.Update(msg)
		return m, cmd
	}

	// Agent picker overlay: pick the backend model CLI.
	if m.selectingAgent {
		agents := claude.Agents()
		switch key {
		case "esc", "A":
			m.selectingAgent = false
			return m, nil
		case "ctrl+c":
			return m.tryQuit(key)
		case "j", "down":
			if m.agentChoice < len(agents)-1 {
				m.agentChoice++
			}
			return m, nil
		case "k", "up":
			if m.agentChoice > 0 {
				m.agentChoice--
			}
			return m, nil
		case "enter":
			name := agents[m.agentChoice]
			bin := claude.BinaryForAgent(name)
			if _, err := exec.LookPath(bin); err != nil {
				m.statusMsg = fmt.Sprintf("%s not found on PATH — keeping %s", bin, claude.AgentName())
				m.selectingAgent = false
				return m, nil
			}
			_ = claude.SelectAgent(name)
			m.statusMsg = "agent: " + claude.AgentName()
			m.selectingAgent = false
			return m, nil
		}
		return m, nil
	}

	// Model picker overlay: pick the model for this review, then start it.
	if m.selectingModel {
		models := claude.Models()
		switch key {
		case "esc":
			m.selectingModel = false
			m.pendingReview = ""
			return m, nil
		case "ctrl+c":
			return m.tryQuit(key)
		case "j", "down":
			if m.modelChoice < len(models)-1 {
				m.modelChoice++
			}
			return m, nil
		case "k", "up":
			if m.modelChoice > 0 {
				m.modelChoice--
			}
			return m, nil
		case "enter":
			claude.SelectModel(models[m.modelChoice])
			url := m.pendingReview
			m.selectingModel = false
			m.pendingReview = ""
			m.resultOffset = 0
			m.statusMsg = "model: " + claude.ModelName()
			var cmd tea.Cmd
			m, cmd = m.enqueue(url)
			if run := m.runs[url]; run != nil && !run.running {
				running, _ := m.runCounts()
				m.statusMsg = fmt.Sprintf("queued behind %d running review(s), model: %s", running, claude.ModelName())
			}
			return m, cmd
		}
		return m, nil
	}

	// When the review-result pane is on screen for the current PR,
	// j/k scroll it and, at either end, move on to the neighbouring PR;
	// Enter re-reviews; Esc dismisses. Keys it has no use for fall
	// through to the list, so a result never has to be dismissed just
	// to get past it.
	if m.inResultView() {
		// Scroll for the rows the pane is rendered with: the footer
		// grows with status, usage and queue lines, and View gives
		// the pane what is left.
		if m.termH > 0 {
			_, _, _, m.resultH = m.chrome()
		}
		switch key {
		case "esc":
			if pr, ok := m.currentPR(); ok {
				delete(m.results, pr.URL)
			}
			m.resultOffset = 0
			return m, nil
		case "q", "ctrl+c":
			return m.tryQuit(key)
		case "j", "down":
			before := m.resultOffset
			m.resultOffset++
			m = m.clampResultOffset()
			if m.resultOffset == before {
				m = m.moveCursor(1) // already at the end
			}
			return m, nil
		case "k", "up":
			if m.resultOffset == 0 {
				return m.moveCursor(-1), nil // already at the top
			}
			m.resultOffset--
			return m, nil
		case "J", "pgdown":
			m.resultOffset += m.resultH - 1
			m = m.clampResultOffset()
			return m, nil
		case "K", "pgup":
			m.resultOffset -= m.resultH - 1
			if m.resultOffset < 0 {
				m.resultOffset = 0
			}
			return m, nil
		case "g", "home":
			m.resultOffset = 0
			return m, nil
		case "G", "end":
			m.resultOffset = 1 << 20
			m = m.clampResultOffset()
			return m, nil
		case "o":
			pr, ok := m.currentPR()
			if !ok {
				return m, nil
			}
			_ = m.openURL(pr.URL)
			return m, nil
		case "enter":
			// Re-review: pick the model first, same as a fresh review.
			pr, ok := m.currentPR()
			if !ok {
				return m, nil
			}
			return m.openModelPicker(pr.URL), nil
		}
	}

	switch key {

	case "q", "ctrl+c":
		// q on a PR under review cancels that review; anywhere else
		// (and Ctrl+C everywhere) it is a request to quit.
		if m.qCancelsReview() && key == "q" {
			return m.cancelRun(m.currentRun().url), nil
		}
		return m.tryQuit(key)

	case "X":
		return m.cancelAll(), nil

	case "l", "right":
		m.focus = (m.focus + 1) % 3
		return m, nil

	case "h", "left":
		m.focus = (m.focus + 2) % 3
		return m, nil

	case "j", "down":
		switch m.focus {
		case focusDetail:
			m.detailOffset++
			m = m.clampDetailOffset()
		case focusComments:
			m.commentsOffset++
			m = m.clampCommentsOffset()
		default: // focusList
			m = m.moveCursor(1)
		}
		return m, nil

	case "k", "up":
		switch m.focus {
		case focusDetail:
			m.detailOffset--
			m = m.clampDetailOffset()
		case focusComments:
			m.commentsOffset--
			m = m.clampCommentsOffset()
		default: // focusList
			m = m.moveCursor(-1)
		}
		return m, nil

	case "J", "pgdown":
		m.commentsOffset += m.commentsH - 1
		m = m.clampCommentsOffset()
		return m, nil

	case "K", "pgup":
		m.commentsOffset -= m.commentsH - 1
		m = m.clampCommentsOffset()
		return m, nil

	case "]":
		m.detailOffset += m.detailH - 1
		m = m.clampDetailOffset()
		return m, nil

	case "[":
		m.detailOffset -= m.detailH - 1
		m = m.clampDetailOffset()
		return m, nil

	case "g", "home":
		m.cursor = 0
		m.listOffset = 0
		return m, nil

	case "G", "end":
		prs := m.prsByTab[m.tab]
		if len(prs) > 0 {
			m.cursor = len(prs) - 1
		}
		m = m.scrollListIntoView()
		return m, nil

	case "esc":
		// First esc clears an active filter; second dismisses the result view.
		if m.filter != "" {
			m.filter = ""
			m.cursor = 0
			return m, nil
		}
		if pr, ok := m.currentPR(); ok {
			delete(m.results, pr.URL)
		}
		return m, nil

	case " ", "space":
		pr, ok := m.currentPR()
		if !ok {
			return m, nil
		}
		if m.seen != nil {
			m.seen.Mark(pr.URL)
			m.seen.Save()
		}
		if _, cached := m.details[pr.URL]; cached {
			return m, nil
		}
		if m.loadingDetail[pr.URL] {
			return m, nil
		}
		m.loadingDetail[pr.URL] = true
		return m, tea.Batch(m.spinner.Tick, m.loadDetail(pr.URL))

	case "d":
		pr, ok := m.currentPR()
		if !ok {
			return m, nil
		}
		m.viewingDiff = true
		if diff, cached := m.diffs[pr.URL]; cached {
			m.diffVP.SetContent(diff)
			m.diffVP.GotoTop()
			return m, nil
		}
		m.loadingDiff[pr.URL] = true
		m.diffVP.SetContent(spinnerLine(m.spinner.View(), "loading diff..."))
		return m, tea.Batch(m.spinner.Tick, m.loadDiff(pr.URL))

	case "a":
		pr, ok := m.currentPR()
		if !ok {
			return m, nil
		}
		m.statusMsg = "approving..."
		return m, m.quickReviewCmd(pr.URL, "APPROVE", "LGTM")

	case "s":
		m.viewingStats = true
		paneW, _ := paneInnerSize(m.termW, m.termH)
		m.statsVP.SetContent(renderStats(m, paneW))
		m.statsVP.GotoTop()
		return m, nil

	case "S", "O":
		// S steps through the sort fields, O flips the direction.
		if key == "S" {
			m.sortBy.field = (m.sortBy.field + 1) % sortFieldCount
		} else {
			m.sortBy.asc = !m.sortBy.asc
		}
		m = m.applySort()
		m.sortBy.remember()
		m.statusMsg = m.sortBy.describe()
		return m, nil

	case "A":
		// Open the agent picker, highlighting the current agent.
		m.selectingAgent = true
		m.agentChoice = 0
		for i, name := range claude.Agents() {
			if name == claude.AgentName() {
				m.agentChoice = i
				break
			}
		}
		return m, nil

	case "b":
		pr, ok := m.currentPR()
		if !ok || m.bookmarks == nil {
			return m, nil
		}
		on := m.bookmarks.Toggle(pr.URL)
		m.bookmarks.Save()
		if on {
			m.statusMsg = "bookmarked"
		} else {
			m.statusMsg = "removed bookmark"
		}
		return m, nil

	case "R":
		// Open the PR's checks page in the browser.
		pr, ok := m.currentPR()
		if !ok {
			return m, nil
		}
		_ = m.openURL(pr.URL + "/checks")
		m.statusMsg = "opened checks page in browser"
		return m, nil

	case "B":
		// Review every bookmarked PR sequentially.
		if m.bookmarks == nil || len(m.bookmarks.URLs) == 0 {
			m.statusMsg = "no bookmarks to batch-review"
			return m, nil
		}
		urls := make([]string, 0, len(m.bookmarks.URLs))
		for u := range m.bookmarks.URLs {
			if m.runs[u] == nil {
				urls = append(urls, u)
			}
		}
		if len(urls) == 0 {
			m.statusMsg = "every bookmark is already under review"
			return m, nil
		}
		sort.Strings(urls)
		// Every bookmark goes through the shared queue, so the batch
		// respects the parallel limit like any other review.
		cmds := make([]tea.Cmd, 0, len(urls))
		for _, u := range urls {
			var cmd tea.Cmd
			m, cmd = m.enqueue(u)
			cmds = append(cmds, cmd)
		}
		m.statusMsg = fmt.Sprintf("queued %d bookmark(s) for review", len(urls))
		return m, tea.Batch(cmds...)

	case "c":
		pr, ok := m.currentPR()
		if !ok {
			return m, nil
		}
		m.viewingChecks = true
		if c, cached := m.checks[pr.URL]; cached {
			m.checksVP.SetContent(c)
			m.checksVP.GotoTop()
			return m, nil
		}
		m.checksVP.SetContent(spinnerLine(m.spinner.View(), "loading checks..."))
		return m, tea.Batch(m.spinner.Tick, m.loadChecks(pr.URL))

	case "tab":
		m.tab = (m.tab + 1) % 3
		m.cursor = 0
		m.listOffset = 0
		m.commentsOffset = 0
		m.detailOffset = 0
		return m, nil

	case "shift+tab":
		m.tab = (m.tab + 2) % 3
		m.cursor = 0
		m.listOffset = 0
		m.commentsOffset = 0
		return m, nil

	case "r":
		// refresh current tab
		m.prsByTab[m.tab] = nil
		m.cursor = 0
		m.listOffset = 0
		m.commentsOffset = 0
		return m, m.loadTab(m.tab)

	case "w":
		m.watching = !m.watching
		if m.watching {
			m.watchGen++
			m.statusMsg = fmt.Sprintf("watch on (%dm)", m.watchMin)
			return m, tickCmd(m.watchGen, m.watchMin)
		}
		m.statusMsg = "watch off"
		return m, nil

	case "/":
		m.filtering = true
		return m, nil

	case "o":
		pr, ok := m.currentPR()
		if !ok {
			return m, nil
		}
		_ = m.openURL(pr.URL)
		return m, nil

	case "enter":
		pr, ok := m.currentPR()
		if !ok {
			return m, nil
		}
		if m.runs[pr.URL] != nil {
			m.statusMsg = "already under review: " + prLabel(pr.URL)
			return m, nil
		}
		return m.openModelPicker(pr.URL), nil
	}

	return m, nil
}

// openModelPicker opens the pre-review model overlay for the given PR,
// highlighting the currently selected model.
func (m Model) openModelPicker(url string) Model {
	m.selectingModel = true
	m.pendingReview = url
	m.modelChoice = 0
	for i, name := range claude.Models() {
		if name == claude.ModelName() {
			m.modelChoice = i
			break
		}
	}
	return m
}

// inResultView reports whether the right column is currently showing
// the review-result panel for the highlighted PR.
func (m Model) inResultView() bool {
	if m.viewingDiff || m.currentRun() != nil {
		return false
	}
	return m.currentResult() != nil
}

// moveCursor moves the list cursor by delta rows, staying inside the
// list, and starts the right pane of the new PR from its top.
func (m Model) moveCursor(delta int) Model {
	next := m.cursor + delta
	if next >= 0 && next < len(m.prsByTab[m.tab]) {
		m.cursor = next
		m.commentsOffset = 0
		m.detailOffset = 0
		m.resultOffset = 0
	}
	return m.scrollListIntoView()
}

// clampResultOffset keeps m.resultOffset within [0, totalLines-visible].
func (m Model) clampResultOffset() Model {
	res := m.currentResult()
	if res == nil {
		m.resultOffset = 0
		return m
	}
	full := m.renderReviewResult(res)
	total := strings.Count(full, "\n") + 1
	visible := m.resultH - 1
	if visible < 1 {
		visible = 1
	}
	max := total - visible
	if max < 0 {
		max = 0
	}
	if m.resultOffset > max {
		m.resultOffset = max
	}
	if m.resultOffset < 0 {
		m.resultOffset = 0
	}
	return m
}

// clampDetailOffset keeps m.detailOffset within [0, totalLines-visible].
func (m Model) clampDetailOffset() Model {
	full := m.renderDetailFull()
	if full == "" {
		m.detailOffset = 0
		return m
	}
	total := strings.Count(full, "\n") + 1
	visible := m.detailH - 1
	if visible < 1 {
		visible = 1
	}
	max := total - visible
	if max < 0 {
		max = 0
	}
	if m.detailOffset > max {
		m.detailOffset = max
	}
	if m.detailOffset < 0 {
		m.detailOffset = 0
	}
	return m
}

// clampCommentsOffset keeps m.commentsOffset within [0, maxOffset]
// where maxOffset is total comment lines minus the visible window.
func (m Model) clampCommentsOffset() Model {
	full := m.renderComments()
	if full == "" {
		m.commentsOffset = 0
		return m
	}
	total := strings.Count(full, "\n") + 1
	visible := m.commentsH - 1
	if visible < 1 {
		visible = 1
	}
	max := total - visible
	if max < 0 {
		max = 0
	}
	if m.commentsOffset > max {
		m.commentsOffset = max
	}
	if m.commentsOffset < 0 {
		m.commentsOffset = 0
	}
	return m
}

// scrollListIntoView adjusts m.listOffset so the cursor's PR (every
// display line of it) is within the visible window. Visible window is
// listH normally, or listH-1 when content overflows (the last row hosts
// the scroll indicator and must stay reserved).
func (m Model) scrollListIntoView() Model {
	if m.termH > 0 {
		_, _, _, m.listH = m.chrome()
	}
	return m.clampListOffset()
}

// clampListOffset does the scrolling for the list height already in
// m.listH.
func (m Model) clampListOffset() Model {
	if m.listH <= 0 {
		return m
	}
	lines, cursorStart, cursorEnd := m.listLines()
	if len(lines) == 0 {
		m.listOffset = 0
		return m
	}
	visible := m.listH
	if len(lines) > m.listH {
		visible = m.listH - 1
		if visible < 1 {
			visible = 1
		}
	}
	m.listOffset = scrollOffset(m.listOffset, cursorStart, cursorEnd, visible)
	return m
}

// scrollOffset moves offset as little as possible so that lines
// start..end fit in a window of visible lines. A block taller than the
// window keeps its first line in view.
func scrollOffset(offset, start, end, visible int) int {
	if end >= offset+visible {
		offset = end - visible + 1
	}
	if start < offset {
		offset = start
	}
	if offset < 0 {
		offset = 0
	}
	return offset
}

func (m Model) loadDetail(url string) tea.Cmd {
	return func() tea.Msg {
		d, err := m.detailFn(m.ctx, url)
		return prDetailMsg{url: url, detail: d, err: err}
	}
}

func (m Model) loadDiff(url string) tea.Cmd {
	return func() tea.Msg {
		d, err := m.diffFn(m.ctx, url)
		return diffLoadedMsg{url: url, diff: d, err: err}
	}
}

func (m Model) loadChecks(url string) tea.Cmd {
	return func() tea.Msg {
		c, err := m.checksFn(m.ctx, url)
		return checksLoadedMsg{url: url, checks: c, err: err}
	}
}

func (m Model) quickReviewCmd(prURL, event, body string) tea.Cmd {
	return func() tea.Msg {
		id, err := m.quickReview(m.ctx, prURL, event, body)
		return quickReviewDoneMsg{url: prURL, event: event, id: id, err: err}
	}
}

// runPipeline executes the pipeline synchronously and returns the
// final reviewDoneMsg. Live progress events are streamed through
// Program.Send (wired up in cmd/prcheck/main.go via ProgressFromEvent).
func (m Model) runPipeline(ctx context.Context, prURL string) tea.Cmd {
	return func() tea.Msg {
		res, err := m.runPipe(ctx, prURL, func(e pipeline.Event) {
			// no-op here; main.go's wrappedEmit forwards events via Program.Send
		})
		msg := reviewDoneMsg{url: prURL, err: err}
		if res != nil {
			msg.reviewID = res.ID
			msg.summary = res.Summary
			msg.aspects = res.Aspects
			msg.comments = res.Comments
		}
		return msg
	}
}
