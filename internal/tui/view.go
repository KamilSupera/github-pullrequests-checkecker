package tui

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/KamilSupera/github-pullrequests-checkecker/internal/claude"
	"github.com/KamilSupera/github-pullrequests-checkecker/internal/github"
)

var (
	reHiddenMarker = regexp.MustCompile(`(?m)^\s*\[//\]:\s*<>\s*\(.*\)\s*$`)
	reHTMLTag      = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	reBlankLines   = regexp.MustCompile(`\n{3,}`)
)

// Theme — "Blade Runner amber." Warm yellows and oranges against a near-
// black backdrop, with a single cool neon-cyan accent for contrast.
//
// Each color is an AdaptiveColor: the Dark variant is the original amber
// scheme (unchanged, shown on dark terminals); the Light variant is a
// darkened warm palette tuned for legibility on white/light backgrounds.
// lipgloss picks the variant from the renderer's HasDarkBackground flag,
// which main() sets once at startup (see cmd/prcheck + internal/tui/theme.go).
// Hex colors degrade gracefully to 256-color when truecolor is off.
var (
	colFG       = lipgloss.AdaptiveColor{Dark: "#f5e6c8", Light: "#2e2410"} // body text
	colSubtext  = lipgloss.AdaptiveColor{Dark: "#b89e5a", Light: "#7a5c12"} // secondary text
	colOverlay  = lipgloss.AdaptiveColor{Dark: "#6b5a2a", Light: "#a98f4e"} // borders / dim
	colMauve    = lipgloss.AdaptiveColor{Dark: "#ffb000", Light: "#b25e00"} // PRIMARY amber
	colBlue     = lipgloss.AdaptiveColor{Dark: "#00bfff", Light: "#0e6fa8"} // cyan accent
	colTeal     = lipgloss.AdaptiveColor{Dark: "#ff8800", Light: "#c05e00"} // deep orange (branch refs)
	colGreen    = lipgloss.AdaptiveColor{Dark: "#a0d060", Light: "#3f8f2e"} // green (pass/approve)
	colYellow   = lipgloss.AdaptiveColor{Dark: "#ffc107", Light: "#b07d00"} // gold (counts)
	colPeach    = lipgloss.AdaptiveColor{Dark: "#ff6f00", Light: "#c25400"} // burnt orange (author)
	colRed      = lipgloss.AdaptiveColor{Dark: "#ff4444", Light: "#c62828"} // alarm red
	colPink     = lipgloss.AdaptiveColor{Dark: "#e5a100", Light: "#9c6b00"} // dark amber (inline path)
	colSurface0 = lipgloss.AdaptiveColor{Dark: "#1a1305", Light: "#ece0c4"} // recessed surface (pills)
	// colOnAccent is text drawn on top of a filled accent color (tabs,
	// badges): near-black on the bright dark-mode fills, near-white on the
	// darker light-mode fills.
	colOnAccent = lipgloss.AdaptiveColor{Dark: "#1a1305", Light: "#fbf4e6"}

	tabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(colOnAccent). // contrasting text on amber bar
			Background(colMauve).
			Padding(0, 1)
	tabInactive = lipgloss.NewStyle().
			Foreground(colSubtext).
			Padding(0, 1)
	errStyle   = lipgloss.NewStyle().Foreground(colRed).Bold(true)
	dim        = lipgloss.NewStyle().Foreground(colOverlay)
	pass       = lipgloss.NewStyle().Foreground(colGreen).Bold(true)
	fail       = lipgloss.NewStyle().Foreground(colRed).Bold(true)
	pending    = lipgloss.NewStyle().Foreground(colYellow)
	hint       = lipgloss.NewStyle().Foreground(colSubtext)
	repoHeader = lipgloss.NewStyle().Bold(true).Foreground(colMauve)
	prNumStyle = lipgloss.NewStyle().Foreground(colBlue).Bold(true)
	prTitle    = lipgloss.NewStyle().Foreground(colFG)
	authorTag  = lipgloss.NewStyle().Foreground(colPeach)
	keyCap     = lipgloss.NewStyle().
			Foreground(colFG).
			Background(colSurface0).
			Bold(true).
			Padding(0, 1)
	keyHelp = lipgloss.NewStyle().Foreground(colSubtext)

	borderColor       = colOverlay
	borderActiveColor = colMauve

	// Status badges (filled pills) — dark text on neon.
	badgeApproved = lipgloss.NewStyle().
			Bold(true).
			Foreground(colOnAccent).
			Background(colGreen).
			Padding(0, 1)
	badgeChanges = lipgloss.NewStyle().
			Bold(true).
			Foreground(colOnAccent).
			Background(colRed).
			Padding(0, 1)
	badgeCommented = lipgloss.NewStyle().
			Foreground(colFG).
			Background(colOverlay).
			Padding(0, 1)
)

// paneInnerSize returns the (width, height) of the CONTENT area inside
// each of the two panes given the full terminal size. Subtracts:
//   - 2 chars per pane for left+right border = 4 total
//   - rows for tab header (1) + footer (1) + breathing room (2) = 4
func paneInnerSize(termW, termH int) (w, h int) {
	w = termW/2 - 2
	if w < 20 {
		w = 20
	}
	h = termH - 4
	if h < 5 {
		h = 5
	}
	return
}

// borderFor returns the border color for a box: bright when it holds the
// current focus, dim otherwise.
func (m Model) borderFor(area focusArea) lipgloss.TerminalColor {
	if m.focus == area {
		return borderActiveColor
	}
	return borderColor
}

// minBodyRows is the fewest rows the panes can be drawn in: the right
// column stacks two bordered boxes of at least 4 and 1 content rows.
const minBodyRows = 9

// chrome renders the header and footer and returns the pane size that
// fits between them. The footer grows with a status message, the usage
// line or the filter line, so the pane height is not a function of the
// terminal size alone. View lays the screen out with this and
// scrollListIntoView sizes the list window with it, so both agree.
func (m Model) chrome() (header, footer string, paneW, paneH int) {
	paneW, paneH = paneInnerSize(m.termW, m.termH)

	// Assemble the chrome first so the body can be sized to whatever room
	// is actually left. The footer grows when a transient status message
	// or active filter line is shown; without this the total would exceed
	// termH and alt-screen would clip the body's bottom border.
	header = m.renderTabs()
	footer = m.renderFooter()
	if u := claude.SessionUsage(); u.Calls > 0 {
		footer = renderUsageLine(u) + "\n" + footer
	}
	// One-line notices are clipped to the terminal: a wrapped line would
	// push the view one row past the screen. One cell goes to the margin.
	lineW := m.termW - 1
	if m.termW <= 0 {
		lineW = 1 << 10 // not sized yet
	}
	if len(m.runs) > 0 {
		running, queued := m.runCounts()
		queue := fmt.Sprintf("review queue: %d running · %d queued · X cancel all", running, queued)
		footer = hint.Render(truncate(queue, lineW)) + "\n" + footer
	}
	if m.statusMsg != "" {
		footer = lipgloss.NewStyle().Foreground(colYellow).Render(truncate(m.statusMsg, lineW)) + "\n" + footer
	}
	if m.filtering || m.filter != "" {
		footer = m.renderFilterLine() + "\n" + footer
	}
	// Indent the whole footer (usage/cost, agent status, filter, key help)
	// so it lines up with the left pane's content, which starts one cell
	// past the box border — matching the PR-list column.
	footer = lipgloss.NewStyle().MarginLeft(1).Render(footer)
	// The legend is help text: on a short terminal it gives up its rows
	// (review line first) before the panes lose theirs.
	legend := strings.Split(m.renderLegend(), "\n")
	if m.termH > 0 {
		room := m.termH - lipgloss.Height(header) - lipgloss.Height(footer) - minBodyRows
		if room < 0 {
			room = 0
		}
		if room < len(legend) {
			legend = legend[:room]
		}
	}
	if len(legend) > 0 {
		header += "\n" + strings.Join(legend, "\n")
	}
	if avail := m.termH - lipgloss.Height(header) - lipgloss.Height(footer); avail > 0 && paneH+2 > avail {
		paneH = avail - 2
		if paneH < 5 {
			paneH = 5
		}
	}
	return header, footer, paneW, paneH
}

func (m Model) View() string {
	header, footer, paneW, paneH := m.chrome()

	// Propagate the (possibly shrunk) height to every body renderer. These
	// are local mutations on the value receiver, and no-ops when nothing
	// shrank.
	m.listH = paneH
	// The footer can change without a key press (a status message
	// arriving), so clamp once more for the rows actually rendered.
	m = m.clampListOffset()
	m.resultH = paneH
	// The cursor can land on a result by other routes than j/k (a tab
	// switch, a reload), so never render from a stale offset.
	m = m.clampResultOffset()
	m.diffVP.Height = paneH
	m.checksVP.Height = paneH
	m.statsVP.Height = paneH

	var body string
	if m.selectingAgent {
		fullW := paneW*2 + 4 // left + right + borders
		pickerPane := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(borderActiveColor).
			Width(fullW - 2).
			Height(paneH).
			MaxHeight(paneH + 2)
		body = pickerPane.Render(m.renderAgentPicker())
	} else if m.selectingModel {
		fullW := paneW*2 + 4 // left + right + borders
		pickerPane := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(borderActiveColor).
			Width(fullW - 2).
			Height(paneH).
			MaxHeight(paneH + 2)
		body = pickerPane.Render(m.renderModelPicker())
	} else if m.viewingStats {
		fullW := paneW*2 + 4 // left + right + borders
		statsPane := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(borderActiveColor).
			Width(fullW - 2).
			Height(paneH).
			MaxHeight(paneH + 2)
		body = statsPane.Render(m.statsVP.View())
	} else {
		leftPane := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(m.borderFor(focusList)).
			Width(paneW).
			Height(paneH).
			MaxHeight(paneH + 2)
		left := m.renderList()
		right := m.renderRightSplit(paneW, paneH)
		body = lipgloss.JoinHorizontal(lipgloss.Top, leftPane.Render(left), right)
	}

	return strings.Join([]string{header, body, footer}, "\n")
}

func (m Model) renderFilterLine() string {
	prompt := lipgloss.NewStyle().Foreground(colMauve).Bold(true).Render("/")
	q := lipgloss.NewStyle().Foreground(colFG).Render(m.filter)
	if m.filtering {
		q += lipgloss.NewStyle().Foreground(colMauve).Render("█")
	}
	tail := ""
	if m.filtering {
		tail = "  " + dim.Render("Enter accept · Esc clear · Ctrl+U wipe")
	} else if m.filter != "" {
		tail = "  " + dim.Render(fmt.Sprintf("(%d matches — / to edit, Esc to clear)", len(m.filteredPRs())))
	}
	return prompt + q + tail
}

// renderFooter shows keycap-style help, switching to a diff-specific
// set of keys when the diff viewer is up.
func (m Model) renderFooter() string {
	type kh struct{ key, help string }
	var items []kh
	if m.viewingDiff {
		items = []kh{
			{"j/k", "scroll"},
			{"n/p", "file ±"},
			{"PgUp/PgDn", "page"},
			{"d/Esc", "back"},
			{"q", "quit"},
		}
	} else {
		items = []kh{
			{"j/k", "move"},
			{"h/l", "focus"},
			{"/", "filter"},
			{"Space", "load"},
			{"d", "diff"},
			{"c", "checks"},
			{"⏎", "review"},
			{"Tab", "tab"},
			{"o", "open"},
			{"A", "agent"},
			{"r", "refresh"},
			{"q", "quit"},
		}
		if m.qCancelsReview() {
			items[len(items)-1].help = "cancel review"
		}
		wLabel := "watch:off"
		if m.watching {
			wLabel = "watch:on"
		}
		items = append(items, kh{"w", wLabel}, kh{"S/O", "sort:" + m.sortBy.label()})
	}
	var parts []string
	for _, it := range items {
		parts = append(parts, keyCap.Render(it.key)+" "+keyHelp.Render(it.help))
	}
	// Leave one column for the footer's left margin (see View).
	return packLines(parts, "  ", m.termW-1)
}

// packLines greedily joins parts with sep, wrapping to a new line whenever
// the next part would overflow width. Keeps the footer fully visible on
// narrow terminals instead of clipping the tail (e.g. "o open").
func packLines(parts []string, sep string, width int) string {
	if width < 1 || len(parts) == 0 {
		return strings.Join(parts, sep)
	}
	sepW := lipgloss.Width(sep)
	var lines []string
	cur := ""
	curW := 0
	for _, p := range parts {
		pw := lipgloss.Width(p)
		switch {
		case cur == "":
			cur, curW = p, pw
		case curW+sepW+pw > width:
			lines = append(lines, cur)
			cur, curW = p, pw
		default:
			cur += sep + p
			curW += sepW + pw
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return strings.Join(lines, "\n")
}

// renderAgentPicker renders the agent-selection overlay: one row per
// selectable backend CLI, the highlighted row marked with a cursor, the
// active agent flagged, and any missing binary called out.
func (m Model) renderAgentPicker() string {
	var b strings.Builder
	b.WriteString(repoHeader.Render("◆ Select agent") + "\n")
	b.WriteString(hint.Render("Backend model CLI used for reviews and Jira fetch.") + "\n\n")
	cursorStyle := lipgloss.NewStyle().Foreground(colMauve).Bold(true)
	for i, name := range claude.Agents() {
		bin := claude.BinaryForAgent(name)
		_, err := exec.LookPath(bin)
		prefix := "  "
		nameStyle := lipgloss.NewStyle().Foreground(colFG)
		if i == m.agentChoice {
			prefix = cursorStyle.Render("❯ ")
			nameStyle = nameStyle.Bold(true)
		}
		line := prefix + nameStyle.Render(name) + dim.Render(" ("+bin+")")
		if name == claude.AgentName() {
			line += pass.Render("  ● current")
		}
		if err != nil {
			line += fail.Render("  ✗ not installed")
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n" +
		keyCap.Render("⏎") + " " + hint.Render("select") + "  " +
		keyCap.Render("j/k") + " " + hint.Render("move") + "  " +
		keyCap.Render("Esc") + " " + hint.Render("cancel"))
	return b.String()
}

// renderModelPicker renders the pre-review model-selection overlay: one
// row per model of the active agent; Enter starts the review with it.
func (m Model) renderModelPicker() string {
	var b strings.Builder
	b.WriteString(repoHeader.Render("◆ Select model") + "\n")
	b.WriteString(hint.Render("Model for this review (agent: "+claude.AgentName()+").") + "\n\n")
	cursorStyle := lipgloss.NewStyle().Foreground(colMauve).Bold(true)
	for i, name := range claude.Models() {
		prefix := "  "
		nameStyle := lipgloss.NewStyle().Foreground(colFG)
		if i == m.modelChoice {
			prefix = cursorStyle.Render("❯ ")
			nameStyle = nameStyle.Bold(true)
		}
		line := prefix + nameStyle.Render(name)
		if desc := claude.ModelDesc(name); desc != "" {
			line += dim.Render("  " + desc)
		}
		if name == claude.ModelName() {
			line += pass.Render("  ● current")
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n" +
		keyCap.Render("⏎") + " " + hint.Render("start review") + "  " +
		keyCap.Render("j/k") + " " + hint.Render("move") + "  " +
		keyCap.Render("Esc") + " " + hint.Render("cancel"))
	return b.String()
}

// renderUsageLine shows the cumulative Claude token usage and cost for
// this session, rendered dim. Placed just above the key-help row.
func renderUsageLine(u claude.Usage) string {
	callWord := "calls"
	if u.Calls == 1 {
		callWord = "call"
	}
	label := lipgloss.NewStyle().Foreground(colMauve).Render("⛁")
	sub := lipgloss.NewStyle().Foreground(colSubtext)
	cached := u.CacheReadTokens + u.CacheCreationTokens
	metered := u.InputTokens+u.OutputTokens+cached > 0 || u.CostUSD > 0
	if !metered && !claude.AgentRecordsUsage() {
		// Cursor (and any backend without usage data) — report calls only.
		// Once something was metered the totals stay, whichever agent is
		// selected now: reviews started earlier may still be spending.
		return label + sub.Render(fmt.Sprintf(" %d %s · tokens n/a (%s)", u.Calls, callWord, claude.AgentName()))
	}
	return label + sub.Render(fmt.Sprintf(
		" %s in · %s out · %s cached · $%.4f · %d %s",
		fmtTokens(u.InputTokens), fmtTokens(u.OutputTokens), fmtTokens(cached),
		u.CostUSD, u.Calls, callWord,
	))
}

// fmtTokens renders a token count compactly: 1234 → "1.2k", 2_000_000 → "2.0M".
func fmtTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func (m Model) renderTabs() string {
	var parts []string
	// Inactive tabs: bright gold count on the default background.
	inactiveCount := lipgloss.NewStyle().Foreground(colYellow).Bold(true)
	// Active tab: count rendered as a small dark-on-light pill that
	// pops against the amber bar.
	activeCount := lipgloss.NewStyle().
		Foreground(colMauve).
		Background(colSurface0).
		Bold(true).
		Padding(0, 1)
	for i := Tab(0); i < 3; i++ {
		name := i.Label()
		active := i == m.tab
		var count string
		if prs, loaded := m.prsByTab[i]; loaded {
			n := fmt.Sprintf("%d", len(prs))
			if active {
				count = activeCount.Render(n)
			} else {
				count = inactiveCount.Render(n)
			}
		} else if err := m.loadErr[i]; err != nil {
			_ = err
			count = errStyle.Render("!")
		} else {
			count = dim.Render("…")
		}
		label := fmt.Sprintf("%s %s", name, count)
		if active {
			parts = append(parts, tabActive.Render(label))
		} else {
			parts = append(parts, tabInactive.Render(label))
		}
	}
	return strings.Join(parts, dim.Render(" │ "))
}

// renderLegend is the two-line key for the list glyphs: the state
// gutter of a PR row, then the reviewer marks on the lines under it.
func (m Model) renderLegend() string {
	c := func(col lipgloss.TerminalColor, s string) string {
		return lipgloss.NewStyle().Foreground(col).Render(s)
	}
	gutter := "  " + strings.Join([]string{
		c(colBlue, "✦") + hint.Render(" new"),
		c(colPeach, "•") + hint.Render(" upd"),
		dim.Render("·") + hint.Render(" seen"),
		c(colGreen, "✓") + hint.Render(" reviewed"),
		c(colYellow, "★") + hint.Render(" saved"),
	}, "  ")
	g := func(state string) string { return reviewerGlyph(github.PRReviewer{State: state}) }
	reviews := "  " + hint.Render("reviews: ") + strings.Join([]string{
		g(github.ReviewApproved) + hint.Render(" approved"),
		g(github.ReviewChangesRequested) + hint.Render(" changes"),
		g(github.ReviewCommented) + hint.Render(" comment"),
		g(github.ReviewDismissed) + hint.Render(" dismissed"),
		g("") + hint.Render(" waiting"),
		c(colYellow, "↻") + hint.Render(" re-asked"),
	}, "  ")
	if m.termW > 0 {
		// A wrapped legend line would push the panes off the screen.
		gutter, reviews = clipToWidth(gutter, m.termW), clipToWidth(reviews, m.termW)
	}
	return gutter + "\n" + reviews
}

func (m Model) renderList() string {
	prs := m.prsByTab[m.tab]
	if err := m.loadErr[m.tab]; err != nil {
		return errStyle.Render("load error: ") + err.Error()
	}
	if prs == nil {
		return spinnerLine(m.spinner.View(), dim.Render("loading PRs..."))
	}
	if len(prs) == 0 {
		return dim.Render("(no PRs)")
	}

	lines, _, _ := m.listLines()
	overflow := len(lines) > m.listH
	maxRows := m.listH
	if overflow {
		// Reserve last row for the scroll indicator so the pane height
		// stays equal to listH (otherwise the bordered pane expands by
		// one row and pushes the tabs off the top of the screen).
		maxRows--
		if maxRows < 1 {
			maxRows = 1
		}
	}
	start := m.listOffset
	if start < 0 {
		start = 0
	}
	if start > len(lines) {
		start = len(lines)
	}
	end := start + maxRows
	if end > len(lines) {
		end = len(lines)
	}
	visible := lines[start:end]

	if overflow {
		up := " "
		if start > 0 {
			up = "↑"
		}
		down := " "
		if end < len(lines) {
			down = "↓"
		}
		visible = append(visible, dim.Render(fmt.Sprintf("  %s%s %d/%d", up, down, end, len(lines))))
	}
	return strings.Join(visible, "\n")
}

// listLines builds the full rendered PR list (including repo headers)
// and returns the first and last display line of the cursor's PR.
func (m Model) listLines() (lines []string, cursorStart, cursorEnd int) {
	paneW, _ := paneInnerSize(m.termW, m.termH)
	titleW := paneW - 18 // extra column for the 2-char state gutter
	if titleW < 10 {
		titleW = 10
	}
	prs := m.filteredPRs()
	groups := groupByRepo(prs)
	idx := 0
	cursorStyle := lipgloss.NewStyle().Foreground(colMauve).Bold(true)
	for _, g := range groups {
		lines = append(lines, repoHeader.Render("● "+truncate(g.name, paneW-4)))
		for _, pr := range g.prs {
			active := idx == m.cursor
			isNew := m.isPRNew(pr)
			st := m.prStateOf(pr)
			var col1 string
			switch {
			case st.fresh:
				col1 = lipgloss.NewStyle().Foreground(colBlue).Bold(true).Render("✦")
			case st.updated:
				col1 = lipgloss.NewStyle().Foreground(colPeach).Bold(true).Render("•")
			default: // seen
				col1 = dim.Render("·")
			}
			// A review in flight or a result waiting to be read
			// outranks the usual bookmark/reviewed mark.
			run, res := m.runs[pr.URL], m.results[pr.URL]
			var col2 string
			switch {
			case run != nil && run.running:
				col2 = lipgloss.NewStyle().Foreground(colYellow).Bold(true).Render(m.runGlyph())
			case run != nil:
				col2 = hint.Render("⧗")
			case res != nil && res.err != nil:
				col2 = errStyle.Render("!")
			case res != nil:
				col2 = lipgloss.NewStyle().Foreground(colGreen).Bold(true).Render("✓")
			case st.bookmarked:
				col2 = lipgloss.NewStyle().Foreground(colYellow).Render("★")
			case st.reviewed:
				col2 = lipgloss.NewStyle().Foreground(colGreen).Render("✓")
			default:
				col2 = " "
			}
			marker := col1 + col2
			dateStr := fmtPRDate(pr.CreatedAt)
			numStr := fmt.Sprintf("#%d", pr.Number)
			// The title gets its usual budget, less whatever the row has
			// no room for: cursor 2 + gutter 2 + date 6 + space + number
			// + space come first. An overflowing row would be wrapped by
			// the pane and throw the scroll maths off.
			titleMax := titleW - 2
			if room := paneW - 1 - (12 + len(numStr)); room < titleMax {
				titleMax = room
			}
			titleText := ""
			if titleMax >= 1 {
				titleText = truncate(pr.Title, titleMax)
			}
			var prefix, date, num, title string
			if active {
				prefix = cursorStyle.Render("❯ ")
				date = lipgloss.NewStyle().Foreground(colSubtext).Render(dateStr)
				num = prNumStyle.Render(numStr)
				title = prTitle.Bold(true).Render(titleText)
				cursorStart, cursorEnd = len(lines), len(lines)
			} else if isNew {
				prefix = "  "
				date = lipgloss.NewStyle().Foreground(colSubtext).Render(dateStr)
				num = lipgloss.NewStyle().Foreground(colFG).Render(numStr)
				title = lipgloss.NewStyle().Foreground(colFG).Render(titleText)
			} else {
				prefix = "  "
				date = dim.Render(dateStr)
				num = dim.Render(numStr)
				title = dim.Render(titleText)
			}
			lines = append(lines, fmt.Sprintf("%s%s%s %s %s", prefix, marker, date, num, title))
			metaStyle := dim
			if active || isNew {
				metaStyle = hint
			}
			lines = append(lines, reviewerLines(pr, paneW-1, metaStyle)...)
			if active {
				cursorEnd = len(lines) - 1
			}
			idx++
		}
	}
	return
}

// Indents of the lines under a PR row: the first carries the author,
// continuation lines sit two cells deeper.
const (
	reviewerIndent     = 7
	reviewerContIndent = 9
)

// reviewerGlyph is the coloured mark for a reviewer's last verdict. A
// verdict followed by a new review request gets the ↻ suffix. A
// dismissed verdict no longer counts, so once they are asked again it
// is a plain open request.
func reviewerGlyph(r github.PRReviewer) string {
	var g string
	switch r.State {
	case github.ReviewApproved:
		g = lipgloss.NewStyle().Foreground(colGreen).Render("✓")
	case github.ReviewChangesRequested:
		g = lipgloss.NewStyle().Foreground(colRed).Render("✗")
	case github.ReviewCommented:
		g = lipgloss.NewStyle().Foreground(colBlue).Render("✎")
	case github.ReviewDismissed:
		if r.Waiting {
			return dim.Render("○")
		}
		return hint.Render("⊘")
	default:
		return dim.Render("○")
	}
	if r.Waiting {
		g += lipgloss.NewStyle().Foreground(colYellow).Render("↻")
	}
	return g
}

// reviewerLines renders the lines under a PR row: "@author → " and one
// glyph+login per reviewer, wrapped so no line is wider than width.
// textStyle colours the author and logins; glyph colours are fixed.
func reviewerLines(pr github.PR, width int, textStyle lipgloss.Style) []string {
	// Widest token a continuation line can hold, and so the widest we
	// ever emit: anything longer is truncated rather than left to the
	// pane to hard-wrap.
	maxTok := width - reviewerContIndent
	if maxTok < 3 {
		maxTok = 3
	}
	// "@" + author + " → " has to fit on the first line.
	author := truncate(pr.Author, width-reviewerIndent-4)
	cur := strings.Repeat(" ", reviewerIndent) + textStyle.Render("@"+author+" → ")

	var tokens []string
	for _, r := range pr.Reviewers {
		g := reviewerGlyph(r)
		login := truncate(r.Login, maxTok-lipgloss.Width(g)-1)
		tokens = append(tokens, g+" "+textStyle.Render(login))
	}
	if len(tokens) == 0 {
		tokens = []string{textStyle.Render(truncate("no reviewers", maxTok))}
	}

	var lines []string
	first := true // no separator before the first token of a line
	for _, tok := range tokens {
		sep := "  "
		if first {
			sep = ""
		}
		if lipgloss.Width(cur)+len(sep)+lipgloss.Width(tok) > width {
			lines = append(lines, strings.TrimRight(cur, " "))
			cur = strings.Repeat(" ", reviewerContIndent)
			sep = ""
		}
		cur += sep + tok
		first = false
	}
	return append(lines, cur)
}

// fmtPRDate parses an RFC3339 timestamp and returns a fixed-width
// "02 Jan" (6 chars). Empty input or parse failure returns 6 spaces so
// list columns stay aligned.
func fmtPRDate(s string) string {
	if s == "" {
		return "      "
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "      "
	}
	return t.Format("02 Jan")
}

// isPRNew reports whether the PR has updates since the user last
// loaded its detail. Unseen PRs are also reported as new.
func (m Model) isPRNew(pr github.PR) bool {
	if m.seen == nil {
		return false
	}
	t, _ := time.Parse(time.RFC3339, pr.UpdatedAt)
	return m.seen.IsNew(pr.URL, t)
}

// prState is the display state of one PR row. Exactly one of
// fresh/updated/seen is true; reviewed and bookmarked are independent.
type prState struct {
	fresh, updated, seen bool
	reviewed             bool
	bookmarked           bool
}

// prStateOf classifies a PR for the list gutter. Pure: reads only the
// seen/reviewed/bookmark stores.
func (m Model) prStateOf(pr github.PR) prState {
	var st prState
	switch {
	case m.seen == nil || !m.seen.Opened(pr.URL):
		st.fresh = true
	default:
		t, _ := time.Parse(time.RFC3339, pr.UpdatedAt)
		if m.seen.IsNew(pr.URL, t) {
			st.updated = true
		} else {
			st.seen = true
		}
	}
	st.reviewed = m.reviewed[pr.URL]
	st.bookmarked = m.bookmarks != nil && m.bookmarks.Has(pr.URL)
	return st
}

type repoGroup struct {
	name string
	prs  []github.PR
}

// groupByRepo returns prs grouped by Repo, preserving the input order
// of PRs within each group. Group order is the order in which each
// repo first appeared in the slice, so the repo holding the first PR
// of the current sort order comes first.
func groupByRepo(prs []github.PR) []repoGroup {
	idx := map[string]int{}
	var groups []repoGroup
	for _, pr := range prs {
		key := pr.Repo
		if key == "" {
			key = "(unknown)"
		}
		if i, ok := idx[key]; ok {
			groups[i].prs = append(groups[i].prs, pr)
			continue
		}
		idx[key] = len(groups)
		groups = append(groups, repoGroup{name: key, prs: []github.PR{pr}})
	}
	return groups
}

// renderRightSplit returns the right column as two stacked bordered
// boxes: detail on top, comments below. Total height equals paneH+2
// so it matches the left pane's outer height.
func (m Model) renderRightSplit(paneW, paneH int) string {
	useFull := m.viewingDiff || m.viewingChecks || m.currentRun() != nil || m.currentResult() != nil
	if useFull {
		// The full right pane is bright whenever focus is on the right.
		rc := borderColor
		if m.focus != focusList {
			rc = borderActiveColor
		}
		fullPane := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(rc).
			Width(paneW).
			Height(paneH).
			MaxHeight(paneH + 2)
		return fullPane.Render(m.renderRight())
	}

	// Allocate ~60% of the right column to detail (it now carries
	// status, labels, assignees, reviewers, description preview), and
	// the rest to comments. Clamp so the smaller box still has room.
	detailH := paneH * 6 / 10
	if detailH < 10 {
		detailH = 10
	}
	commentsH := paneH - 2 - detailH
	if commentsH < 4 {
		detailH = paneH - 2 - 4
		if detailH < 4 {
			detailH = 4
		}
		commentsH = paneH - 2 - detailH
		if commentsH < 1 {
			commentsH = 1
		}
	}

	detailBox := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(m.borderFor(focusDetail)).
		Width(paneW).
		Height(detailH).
		MaxHeight(detailH + 2).
		Render(m.renderDetailWindow(detailH, paneW))

	commentsBox := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(m.borderFor(focusComments)).
		Width(paneW).
		Height(commentsH).
		MaxHeight(commentsH + 2).
		Render(m.renderCommentsWindow(commentsH, paneW))

	return lipgloss.JoinVertical(lipgloss.Left, detailBox, commentsBox)
}

// renderCommentsWindow returns the comments content sliced to the
// available height, with a scroll indicator on the last row when the
// content overflows. Each line is clipped to the pane width so the
// bordered box never expands vertically due to terminal wrapping.
func (m Model) renderCommentsWindow(h, paneW int) string {
	full := m.renderComments()
	if full == "" {
		return ""
	}
	lines := strings.Split(full, "\n")
	overflow := len(lines) > h
	maxRows := h
	if overflow {
		maxRows--
		if maxRows < 1 {
			maxRows = 1
		}
	}
	start := m.commentsOffset
	if start > len(lines) {
		start = len(lines)
	}
	if start < 0 {
		start = 0
	}
	end := start + maxRows
	if end > len(lines) {
		end = len(lines)
	}
	visible := lines[start:end]
	if overflow {
		up := " "
		if start > 0 {
			up = "↑"
		}
		down := " "
		if end < len(lines) {
			down = "↓"
		}
		visible = append(visible, dim.Render(fmt.Sprintf("  %s%s %d/%d  J/K scroll", up, down, end, len(lines))))
	}
	for i, ln := range visible {
		if lipgloss.Width(ln) > paneW {
			visible[i] = clipToWidth(ln, paneW)
		}
	}
	return strings.Join(visible, "\n")
}

// clipToWidth truncates s so its visible width does not exceed w. It
// preserves ANSI escape sequences; only printable runes are counted.
func clipToWidth(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	// Re-render rune by rune until width exceeds w. We approximate by
	// trimming runes off the end and re-measuring; cheap for the rare
	// over-wide case.
	runes := []rune(s)
	for len(runes) > 0 && lipgloss.Width(string(runes)) > w {
		runes = runes[:len(runes)-1]
	}
	return string(runes)
}

func (m Model) renderRight() string {
	if m.viewingDiff {
		return m.diffVP.View()
	}
	if m.viewingChecks {
		return m.checksVP.View()
	}
	// Progress and result belong to the PR under the cursor; moving
	// the cursor to another PR shows that PR's own state.
	if run := m.currentRun(); run != nil {
		return m.renderProgress(run)
	}
	if m.currentResult() != nil {
		return m.renderResultWindow(m.resultH)
	}
	return m.renderDetail()
}

// renderResultWindow slices the review-result content to fit resultH
// rows. Last row shows a scroll indicator when content overflows.
func (m Model) renderResultWindow(h int) string {
	res := m.currentResult()
	if res == nil {
		return ""
	}
	full := m.renderReviewResult(res)
	if full == "" {
		return ""
	}
	lines := strings.Split(full, "\n")
	overflow := len(lines) > h
	maxRows := h
	if overflow {
		maxRows--
		if maxRows < 1 {
			maxRows = 1
		}
	}
	start := m.resultOffset
	if start > len(lines) {
		start = len(lines)
	}
	if start < 0 {
		start = 0
	}
	end := start + maxRows
	if end > len(lines) {
		end = len(lines)
	}
	visible := lines[start:end]
	if overflow {
		up := " "
		if start > 0 {
			up = "↑"
		}
		down := " "
		if end < len(lines) {
			down = "↓"
		}
		visible = append(visible, dim.Render(fmt.Sprintf("  %s%s %d/%d  j/k scroll", up, down, end, len(lines))))
	}
	return strings.Join(visible, "\n")
}

// spinnerLine combines an active spinner frame with a message.
func spinnerLine(frame, msg string) string {
	return frame + " " + msg
}

// renderDetailWindow slices the detail content to detailH rows.
// When content overflows, the last row holds a scroll indicator.
func (m Model) renderDetailWindow(h, paneW int) string {
	full := m.renderDetailFull()
	if full == "" {
		return ""
	}
	lines := strings.Split(full, "\n")
	overflow := len(lines) > h
	maxRows := h
	if overflow {
		maxRows--
		if maxRows < 1 {
			maxRows = 1
		}
	}
	start := m.detailOffset
	if start > len(lines) {
		start = len(lines)
	}
	if start < 0 {
		start = 0
	}
	end := start + maxRows
	if end > len(lines) {
		end = len(lines)
	}
	visible := lines[start:end]
	if overflow {
		up := " "
		if start > 0 {
			up = "↑"
		}
		down := " "
		if end < len(lines) {
			down = "↓"
		}
		visible = append(visible, dim.Render(fmt.Sprintf("  %s%s %d/%d  [/] scroll", up, down, end, len(lines))))
	}
	for i, ln := range visible {
		if lipgloss.Width(ln) > paneW {
			visible[i] = clipToWidth(ln, paneW)
		}
	}
	return strings.Join(visible, "\n")
}

// renderDetail is the public name kept for renderRight's fall-through;
// it returns a single-screen view (no scroll). Used when the right
// pane is showing the result of a finished pipeline.
func (m Model) renderDetail() string { return m.renderDetailFull() }

func (m Model) renderDetailFull() string {
	pr, ok := m.currentPR()
	if !ok {
		return dim.Render("(no selection)")
	}
	d := m.details[pr.URL]
	if d == nil {
		var b strings.Builder
		fmt.Fprintf(&b, "#%d %s\n", pr.Number, pr.Title)
		if pr.Repo != "" {
			fmt.Fprintf(&b, "%s\n", dim.Render(pr.Repo))
		}
		if m.loadingDetail[pr.URL] {
			fmt.Fprintf(&b, "\n%s\n", spinnerLine(m.spinner.View(), "loading detail..."))
		} else {
			fmt.Fprintf(&b, "\n%s\n", hint.Render("Press Space to load detail."))
		}
		return b.String()
	}
	label := lipgloss.NewStyle().Foreground(colMauve).Bold(true).Width(8)
	var b strings.Builder
	paneW, _ := paneInnerSize(m.termW, m.termH)
	bodyW := paneW - 2

	fmt.Fprintf(&b, "%s%s\n", label.Render("title"), prTitle.Render(d.Title))
	fmt.Fprintf(&b, "%s%s\n", label.Render("status"), renderStatusLine(d))
	fmt.Fprintf(&b, "%s%s %s %s\n",
		label.Render("branch"),
		lipgloss.NewStyle().Foreground(colTeal).Render(d.HeadRefName),
		dim.Render("→"),
		lipgloss.NewStyle().Foreground(colTeal).Render(d.BaseRefName),
	)
	fmt.Fprintf(&b, "%s%s\n", label.Render("author"), authorTag.Render("@"+d.Author))

	var p, f, q int
	for _, c := range d.Checks {
		switch {
		case c.Status != "COMPLETED":
			q++
		case c.Conclusion == "SUCCESS":
			p++
		default:
			f++
		}
	}
	checks := fmt.Sprintf("%s %s %s",
		pass.Render(fmt.Sprintf("✓ %d", p)),
		fail.Render(fmt.Sprintf("✗ %d", f)),
		pending.Render(fmt.Sprintf("◷ %d", q)),
	)
	fmt.Fprintf(&b, "%s%s\n", label.Render("checks"), checks)

	if d.ChangedFiles > 0 || d.Additions > 0 || d.Deletions > 0 {
		fmt.Fprintf(&b, "%s%s %s %s\n", label.Render("diff"),
			dim.Render(fmt.Sprintf("%d files", d.ChangedFiles)),
			pass.Render(fmt.Sprintf("+%d", d.Additions)),
			fail.Render(fmt.Sprintf("-%d", d.Deletions)),
		)
	}

	if len(d.Labels) > 0 {
		fmt.Fprintf(&b, "%s%s\n", label.Render("labels"), renderLabels(d.Labels))
	}
	if len(d.Assignees) > 0 {
		fmt.Fprintf(&b, "%s%s\n", label.Render("assigned"), renderUserList(d.Assignees))
	}
	if len(d.ReviewRequests) > 0 {
		fmt.Fprintf(&b, "%s%s\n", label.Render("review"), renderUserList(d.ReviewRequests))
	}
	if d.UpdatedAt != "" {
		fmt.Fprintf(&b, "%s%s\n", label.Render("updated"), dim.Render(shortTime(d.UpdatedAt)))
	}

	if rendered := renderMarkdown(d.Body, bodyW); rendered != "" {
		fmt.Fprintf(&b, "\n%s\n%s\n", repoHeader.Render("◆ Description"), rendered)
	}

	fmt.Fprintf(&b, "\n%s %s", keyCap.Render("⏎"), hint.Render("run review"))
	return b.String()
}

// renderStatusLine renders a row of compact pills: state, draft flag,
// review decision, and merge state. Only present ones render.
func renderStatusLine(d *github.PRDetail) string {
	var parts []string
	switch d.State {
	case "OPEN":
		parts = append(parts, lipgloss.NewStyle().Bold(true).Foreground(colOnAccent).Background(colGreen).Padding(0, 1).Render("OPEN"))
	case "CLOSED":
		parts = append(parts, lipgloss.NewStyle().Bold(true).Foreground(colOnAccent).Background(colRed).Padding(0, 1).Render("CLOSED"))
	case "MERGED":
		parts = append(parts, lipgloss.NewStyle().Bold(true).Foreground(colOnAccent).Background(colMauve).Padding(0, 1).Render("MERGED"))
	}
	if d.IsDraft {
		parts = append(parts, badgeCommented.Render("DRAFT"))
	}
	switch d.ReviewDecision {
	case "APPROVED":
		parts = append(parts, badgeApproved.Render("APPROVED"))
	case "CHANGES_REQUESTED":
		parts = append(parts, badgeChanges.Render("CHANGES"))
	case "REVIEW_REQUIRED":
		parts = append(parts, lipgloss.NewStyle().Bold(true).Foreground(colOnAccent).Background(colYellow).Padding(0, 1).Render("REVIEW REQ"))
	}
	switch d.Mergeable {
	case "CONFLICTING":
		parts = append(parts, badgeChanges.Render("CONFLICT"))
	case "MERGEABLE":
		// quiet — most of the time this is true
	}
	if len(parts) == 0 {
		return dim.Render("—")
	}
	return strings.Join(parts, " ")
}

func renderLabels(labels []github.Label) string {
	var parts []string
	for _, l := range labels {
		parts = append(parts, lipgloss.NewStyle().Foreground(colYellow).Render("#"+l.Name))
	}
	return strings.Join(parts, " ")
}

func renderUserList(us []github.User) string {
	var parts []string
	for _, u := range us {
		parts = append(parts, authorTag.Render("@"+u.Login))
	}
	return strings.Join(parts, " ")
}

// stripCommentMarkdown removes hidden markdown markers + HTML tags
// from a PR body so it reads cleanly in the detail pane.
func stripCommentMarkdown(s string) string {
	s = reHiddenMarker.ReplaceAllString(s, "")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = reBlankLines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// renderComments returns reviews + discussion + inline comments. Empty
// string when nothing to show (so the comments box can collapse).
func (m Model) renderComments() string {
	pr, ok := m.currentPR()
	if !ok {
		return ""
	}
	d := m.details[pr.URL]
	if d == nil {
		return ""
	}
	if len(d.Reviews) == 0 && len(d.Comments) == 0 && len(d.Inline) == 0 {
		return dim.Render("(no comments)")
	}

	paneW, _ := paneInnerSize(m.termW, m.termH)
	bodyW := paneW - 2
	var b strings.Builder

	if len(d.Reviews) > 0 {
		fmt.Fprintf(&b, "%s\n", repoHeader.Render("◆ Reviews"))
		for _, r := range d.Reviews {
			var state string
			switch r.State {
			case "APPROVED":
				state = badgeApproved.Render("APPROVED")
			case "CHANGES_REQUESTED":
				state = badgeChanges.Render("CHANGES")
			case "COMMENTED":
				state = badgeCommented.Render("COMMENT")
			default:
				state = badgeCommented.Render(r.State)
			}
			fmt.Fprintf(&b, "%s %s %s\n", state, authorTag.Render("@"+r.Author()), dim.Render(shortTime(r.SubmittedAt)))
			body := renderMarkdown(r.Body, bodyW-2)
			if body != "" {
				for _, line := range strings.Split(body, "\n") {
					fmt.Fprintf(&b, "  %s\n", line)
				}
			}
		}
	}

	if len(d.Comments) > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s\n", repoHeader.Render(fmt.Sprintf("◆ Comments (%d)", len(d.Comments))))
		for _, c := range d.Comments {
			body := renderMarkdown(c.Body, bodyW-2)
			if body == "" {
				continue
			}
			fmt.Fprintf(&b, "%s %s\n", authorTag.Render("@"+c.Author()), dim.Render(shortTime(c.CreatedAt)))
			for _, line := range strings.Split(body, "\n") {
				fmt.Fprintf(&b, "  %s\n", line)
			}
		}
	}

	if len(d.Inline) > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s\n", repoHeader.Render(fmt.Sprintf("◆ Inline (%d)", len(d.Inline))))
		for _, ic := range d.Inline {
			body := renderMarkdown(ic.Body, bodyW-2)
			fmt.Fprintf(&b, "%s %s\n", lipgloss.NewStyle().Foreground(colPink).Render(fmt.Sprintf("%s:%d", ic.Path, ic.Line)), authorTag.Render("@"+ic.User.Login))
			for _, line := range strings.Split(body, "\n") {
				fmt.Fprintf(&b, "  %s\n", line)
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// shortTime returns the date portion of an ISO timestamp (YYYY-MM-DD).
func shortTime(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

// wrap splits s into lines at most w columns wide, respecting any
// existing newlines. Operates on runes (not bytes) so multibyte
// characters never get sliced mid-codepoint.
func wrap(s string, w int) []string {
	if w < 10 {
		w = 10
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		if para == "" {
			out = append(out, "")
			continue
		}
		runes := []rune(para)
		for len(runes) > w {
			cut := w
			// prefer breaking at the last space inside the window
			for i := w - 1; i > w/2; i-- {
				if runes[i] == ' ' {
					cut = i
					break
				}
			}
			out = append(out, string(runes[:cut]))
			// skip any leading spaces on the next slice
			j := cut
			for j < len(runes) && runes[j] == ' ' {
				j++
			}
			runes = runes[j:]
		}
		if len(runes) > 0 {
			out = append(out, string(runes))
		}
	}
	return out
}

// cleanCommentBody strips bot-noise so the comments box stays readable.
// Removes hidden markdown markers, HTML tags, and collapses runs of
// blank lines.
func cleanCommentBody(s string) string {
	s = reHiddenMarker.ReplaceAllString(s, "")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = reBlankLines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// runGlyph is the one-cell list mark of a running review: the spinner
// frame, or a static mark when the spinner has no frame to give.
func (m Model) runGlyph() string {
	if g := m.spinner.View(); lipgloss.Width(g) == 1 {
		return g
	}
	return "▶"
}

func (m Model) renderProgress(run *reviewRun) string {
	head := lipgloss.NewStyle().Foreground(colMauve).Bold(true)
	with := "with " + claude.SelectionLabel(run.ctx)
	if !run.running {
		running, _ := m.runCounts()
		return head.Render("Queued for review") + "\n" + hint.Render(with) + "\n\n" +
			hint.Render(fmt.Sprintf("Waiting for a free slot: %d of %d running.", running, m.parallelLimit())) + "\n\n" +
			keyCap.Render("q") + " " + hint.Render("remove from queue")
	}
	var b strings.Builder
	title := "Running review pipeline"
	if run.canceled {
		title = "Cancelling review"
	}
	b.WriteString(head.Render(title) + " " + m.spinner.View() + "\n" + hint.Render(with) + "\n\n")
	for _, s := range run.steps {
		b.WriteString(renderStepRow(m.spinner.View(), s) + "\n")
	}
	if !run.canceled {
		b.WriteString("\n" + keyCap.Render("q") + " " + hint.Render("cancel this review"))
	}
	return b.String()
}

func renderStepRow(spin string, s stepRec) string {
	var icon string
	switch s.status {
	case "start":
		icon = lipgloss.NewStyle().Foreground(colMauve).Render(spin)
	case "done":
		icon = pass.Render("✓")
	case "skip":
		icon = dim.Render("∅")
	case "warn":
		icon = pending.Render("⚠")
	case "error":
		icon = fail.Render("✗")
	default:
		icon = dim.Render("·")
	}
	stepName := lipgloss.NewStyle().Foreground(colMauve).Bold(true).Width(8).Render(s.step)
	note := s.note
	if s.err != nil {
		note = fmt.Sprintf("%s (%v)", note, s.err)
	}
	if note == "" {
		note = dim.Render("…")
	} else {
		note = lipgloss.NewStyle().Foreground(colFG).Render(note)
	}
	return fmt.Sprintf("%s %s %s", icon, stepName, note)
}

func (m Model) renderReviewResult(res *reviewDoneMsg) string {
	if res.err != nil {
		return errStyle.Render("Pipeline failed: ") + res.err.Error()
	}
	paneW, _ := paneInnerSize(m.termW, m.termH)
	bodyW := paneW - 2

	var b strings.Builder
	header := lipgloss.NewStyle().Foreground(colMauve).Bold(true).Render(
		fmt.Sprintf("✓ Pending review #%d posted", res.reviewID),
	)
	b.WriteString(header + "\n")
	b.WriteString(hint.Render("Open in GitHub to submit/edit.") + "\n\n")

	if s := strings.TrimSpace(res.summary); s != "" {
		b.WriteString(repoHeader.Render("◆ Summary") + "\n")
		for _, line := range wrap(s, bodyW) {
			b.WriteString(line + "\n")
		}
		b.WriteString("\n")
	}

	if len(res.aspects) > 0 {
		b.WriteString(repoHeader.Render("◆ Aspects checked") + "\n")
		for _, a := range res.aspects {
			b.WriteString(aspectLine(a, bodyW) + "\n")
		}
		b.WriteString("\n")
	}

	if n := len(res.comments); n > 0 {
		b.WriteString(repoHeader.Render(fmt.Sprintf("◆ Inline comments (%d)", n)) + "\n")
		suggestLabel := lipgloss.NewStyle().Foreground(colTeal).Bold(true).Render("↳ fix:")
		for _, c := range res.comments {
			loc := lipgloss.NewStyle().Foreground(colPink).Render(fmt.Sprintf("%s:%d", c.Path, c.Line))
			sev := severityBadge(c.Severity)
			b.WriteString(sev + " " + loc + "\n")
			body := strings.TrimPrefix(c.Body, "["+c.Severity+"] ")
			// Pipeline appends "**Suggested fix:** ..." to Body when the
			// suggestion field is non-empty. Strip it so we render the
			// suggestion with its own label/color below.
			if c.Suggestion != "" {
				body = strings.TrimSpace(strings.TrimSuffix(body, "**Suggested fix:** "+c.Suggestion))
			}
			for _, line := range wrap(body, bodyW) {
				b.WriteString("  " + line + "\n")
			}
			if s := strings.TrimSpace(c.Suggestion); s != "" {
				for i, line := range wrap(s, bodyW-2) {
					if i == 0 {
						b.WriteString("  " + suggestLabel + " " + line + "\n")
					} else {
						b.WriteString("        " + line + "\n")
					}
				}
			}
		}
	}

	b.WriteString("\n" + keyCap.Render("o") + " " + hint.Render("open in browser") + "  " +
		keyCap.Render("⏎") + " " + hint.Render("re-review") + "  " +
		keyCap.Render("Esc") + " " + hint.Render("close") + "  " +
		keyCap.Render("j/k") + " " + hint.Render("scroll, then next PR"))
	return b.String()
}

// aspectLine renders one row of the aspects-checked checklist:
// icon + name + optional note. Note is wrapped underneath.
func aspectLine(a claude.Aspect, w int) string {
	var icon, name string
	switch a.Status {
	case "ok":
		icon = pass.Render("✓")
	case "issue":
		icon = fail.Render("✗")
	case "missing":
		icon = pending.Render("⚠")
	case "n/a":
		icon = dim.Render("·")
	default:
		icon = dim.Render("·")
	}
	name = lipgloss.NewStyle().Foreground(colFG).Render(strings.ReplaceAll(a.Name, "_", " "))
	row := fmt.Sprintf("  %s %s", icon, name)
	if a.Note != "" && a.Status != "ok" {
		row += "\n"
		for _, line := range wrap(a.Note, w-4) {
			row += "    " + dim.Render(line) + "\n"
		}
		row = strings.TrimRight(row, "\n")
	}
	return row
}

func severityBadge(sev string) string {
	style := lipgloss.NewStyle().Bold(true).Padding(0, 1).Foreground(colOnAccent)
	switch sev {
	case "blocker":
		return style.Background(colRed).Render("BLOCKER")
	case "major":
		return style.Background(colPeach).Render("MAJOR")
	case "minor":
		return style.Background(colYellow).Render("MINOR")
	case "nit":
		return style.Background(colOverlay).Foreground(colFG).Render("nit")
	}
	return dim.Render(sev)
}

// truncate shortens s to at most n terminal cells, ending it with an
// ellipsis when something was cut. Cells, not runes: a CJK character
// takes two.
func truncate(s string, n int) string {
	if n < 1 {
		n = 1
	}
	if lipgloss.Width(s) <= n {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r))+1 > n {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}
