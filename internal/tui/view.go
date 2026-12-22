package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
)

const (
	minSidebarW = 22
	bottomH     = 7
	statusH     = 1

	zonePaneSidebar   = "pane-sidebar"
	zonePaneBrowser   = "pane-browser"
	zonePaneInspector = "pane-inspector"
	zonePaneProcesses = "pane-processes"
	zonePaneMetadata  = "pane-metadata"
)

// View renders the whole screen in a Superfile-inspired multi-pane layout:
// Top row:    [Sidebar] [Resource Browser] [Active Inspector/Analysis Pane]
// Bottom row: [Processes / Pulse] [Actions]
// Footer:     [Live status bar + compact hints]
func (m Model) View() string {
	if m.width == 0 || m.height == 0 {
		return m.tr().Starting
	}
	if m.focus == FocusCommand || m.showHelp {
		return zone.Scan(lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.renderHelp()))
	}

	botH := bottomH
	if m.height < 20 {
		botH = max(5, m.height/3)
	}
	topH := max(6, m.height-botH-statusH)

	return zone.Scan(lipgloss.JoinVertical(lipgloss.Left,
		m.renderTopRow(topH),
		m.renderBottomRow(botH),
		m.renderStatusBar(m.width),
	))
}

func (m Model) renderStatusBar(w int) string {
	s := m.styles
	prefix := ""
	if m.readOnly {
		prefix = s.StatusBadge(HealthDegraded, " RO ") + " "
	}
	if m.focus == FocusFilter {
		bar := prefix + m.filterInput.View() + "  " + s.Muted.Render("(enter apply · esc clear)")
		return " " + truncate(bar, max(1, w-2))
	}
	if m.filterQuery != "" {
		prefix += s.StatusBadge(HealthInfo, " filter:"+truncate(m.filterQuery, 16)+" ") + " "
	}

	st := m.status
	if st == "" {
		st = "ready"
	}
	stStyle := s.Muted
	lower := strings.ToLower(st)
	switch {
	case strings.Contains(lower, "error") || strings.Contains(lower, "unavailable") || strings.Contains(lower, "failed") || strings.HasPrefix(st, IconClose):
		stStyle = s.Err
	case strings.Contains(lower, "partial") || strings.Contains(lower, "warn") || strings.Contains(lower, "confirm") || strings.Contains(lower, "unknown"):
		stStyle = s.Warn
	case strings.HasPrefix(st, IconCheck) || strings.Contains(lower, "connected") || strings.Contains(lower, "ready"):
		stStyle = s.OK
	}

	prefixW := lipgloss.Width(prefix)
	hint := ""
	switch {
	case w >= 78:
		hint = "? pulse · / cmd · f filter · q quit"
	case w >= 64:
		hint = "? pulse · / cmd · q quit"
	}
	hintW := lipgloss.Width(hint)
	availLeft := max(4, w-prefixW-2)
	if hintW > 0 {
		availLeft = max(4, w-prefixW-hintW-4)
	}
	leftPlain := truncate(st, availLeft)
	left := prefix + stStyle.Render(leftPlain)
	if hint == "" {
		return " " + left
	}
	gap := max(1, w-prefixW-lipgloss.Width(leftPlain)-hintW-2)
	return " " + left + strings.Repeat(" ", gap) + s.Muted.Render(hint) + " "
}

func (m Model) topColumnWidths() (sideW, browserW, inspectorW int) {
	sideW = max(minSidebarW, m.width/6)
	remW := max(20, m.width-sideW)
	browserW = max(28, remW*32/100)
	if remW > 68 {
		browserW = min(browserW, remW-40)
	} else {
		browserW = min(browserW, max(20, remW/2))
	}
	inspectorW = max(20, remW-browserW)
	return sideW, browserW, inspectorW
}

func (m Model) renderTopRow(h int) string {
	sideW, browserW, inspectorW := m.topColumnWidths()

	return lipgloss.JoinHorizontal(lipgloss.Top,
		zone.Mark(zonePaneSidebar, m.renderSidebar(sideW, h)),
		zone.Mark(zonePaneBrowser, m.renderBrowser(browserW, h)),
		zone.Mark(zonePaneInspector, m.renderInspector(inspectorW, h)),
	)
}

func (m Model) renderBottomRow(h int) string {
	w1 := m.width / 2
	w2 := m.width - w1

	return lipgloss.JoinHorizontal(lipgloss.Top,
		zone.Mark(zonePaneProcesses, m.renderProcessesBox(w1, h)),
		zone.Mark(zonePaneMetadata, m.renderActionsBox(w2, h)),
	)
}

func (m Model) sectionDivider(title string, innerW int) string {
	s := m.styles
	prefix := "▪ " + title + " "
	rem := max(1, innerW-lipgloss.Width(prefix)-2)
	return s.Section.Render(prefix) + s.Muted.Render(strings.Repeat("─", rem))
}

func (m Model) renderSidebar(w, h int) string {
	s := m.styles
	tr := m.tr()
	innerW := max(8, w-2)
	var b strings.Builder

	b.WriteString("  " + s.Title.Render("✦ OkShield") + "\n\n")

	icons := [...]string{"🐳", "⇄ ", "▣ ", "◈ "}
	for i := View(0); i <= ViewImages; i++ {
		cursor := "  "
		style := s.Text
		if i == m.view {
			cursor = s.Title.Render("> ")
			style = s.Selected
		}
		item := fmt.Sprintf("%s%s %s", cursor, icons[i], style.Render(tr.Views[i]))
		b.WriteString(zone.Mark(fmt.Sprintf("view-%d", i), item) + "\n")
	}

	b.WriteByte('\n')
	b.WriteString(m.sectionDivider("Host", innerW) + "\n")
	fmt.Fprintf(&b, "  %s %s\n", s.Muted.Render("host"), s.Text.Render(truncate(m.hostname, max(4, innerW-9))))
	fmt.Fprintf(&b, "  %s %s\n", s.Muted.Render("dkr"), m.connGlyph(m.docker))
	fmt.Fprintf(&b, "  %s %s\n\n", s.Muted.Render("mem"), s.Warn.Render(humanBytes(m.memAlloc)))

	controls := []struct {
		key, label, zoneID string
	}{
		{"↑/↓", tr.CtrlScroll, ""},
		{"1-4", tr.CtrlViews, ""},
		{"←/→", tr.CtrlTabs, ""},
		{"tab", tr.CtrlFocus, ""},
		{"?", tr.CtrlWhatsup, "action-whatsup"},
		{"/", tr.CtrlCommand, "action-command"},
		{"q", tr.CtrlQuit, "action-quit"},
	}
	for i, kv := range controls {
		entry := fmt.Sprintf("  %s %s",
			s.Key.Render(fmt.Sprintf("%-7s", kv.key)),
			s.Muted.Render(kv.label),
		)
		if kv.zoneID != "" {
			entry = zone.Mark(kv.zoneID, entry)
		}
		b.WriteString(entry)
		if i < len(controls)-1 {
			b.WriteByte('\n')
		}
	}

	borderColor := ColorSidebar
	if m.focus == FocusSidebar {
		borderColor = ColorFocus
	}
	return renderBox(boxSpec{
		Width:       w,
		Height:      h,
		BorderColor: borderColor,
		Body:        b.String(),
	})
}

func (m Model) renderBrowser(w, h int) string {
	s := m.styles
	pathLabel := "/docker/containers"
	switch m.view {
	case ViewNetworks:
		pathLabel = "/docker/networks"
	case ViewVolumes:
		pathLabel = "/docker/volumes"
	case ViewImages:
		pathLabel = "/docker/images"
	}
	if m.filterQuery != "" {
		pathLabel += " [" + truncate(m.filterQuery, 12) + "]"
	}
	header := s.Title.Render("🐳 " + pathLabel)

	// Subtract 2 border rows + 2 header/divider rows.
	bodyRows := max(1, h-4)
	body := m.renderList(max(6, w-4), bodyRows)

	total := m.itemCount()
	pos := 0
	if total > 0 {
		pos = m.cursor + 1
	}

	borderColor := ColorSecondary
	if m.focus == FocusSidebar {
		borderColor = ColorFocus
	}
	return renderBox(boxSpec{
		Width:       w,
		Height:      h,
		BorderColor: borderColor,
		Header:      header,
		Body:        body,
		FootBadges:  []string{"Browser", fmt.Sprintf("%d/%d", pos, total)},
	})
}

func (m Model) renderInspector(w, h int) string {
	s := m.styles
	tr := m.tr()
	tabs := make([]string, 0, tabCount)
	for t := Tab(0); t < tabCount; t++ {
		label := tr.Tabs[t]
		var tabStr string
		if t == m.tab {
			tabStr = s.Title.Render("▸ " + label)
		} else {
			tabStr = s.Muted.Render(label)
		}
		tabs = append(tabs, zone.Mark(fmt.Sprintf("tab-%d", t), tabStr))
	}
	header := strings.Join(tabs, s.Muted.Render(" │ "))

	bodyRows := max(1, h-4)
	contentW := max(1, w-4)
	rawBody := m.inspectorBody(bodyRows)
	if m.tab != TabMetrics {
		rawBody = wrapBody(rawBody, contentW)
	}
	body := scrollLines(rawBody, m.mainScroll, bodyRows)

	borderColor := ColorSecondary
	if m.focus == FocusMain {
		borderColor = ColorFocus
	}
	footBadges := []string{tr.Tabs[m.tab], fmt.Sprintf("%d/%d", int(m.tab)+1, int(tabCount))}
	if m.toast != "" {
		footBadges = append([]string{m.toast}, footBadges...)
	}
	return renderBox(boxSpec{
		Width:       w,
		Height:      h,
		BorderColor: borderColor,
		Header:      header,
		Body:        body,
		FootBadges:  footBadges,
	})
}

func (m Model) inspectorBody(bodyRows int) string {
	switch m.tab {
	case TabSummary:
		return m.renderPulse(bodyRows)
	case TabMetrics:
		return m.renderMetrics(bodyRows)
	case TabDetails:
		return m.renderDetails()
	case TabLogs:
		return m.renderLogs(bodyRows)
	}
	return ""
}

func (m Model) renderProcessesBox(w, h int) string {
	s := m.styles
	var b strings.Builder
	unhealthy := 0
	if m.hasPulse && len(m.pulse.Containers) > 0 {
		fmt.Fprintf(&b, "%s %d ok  %s %d warn  %s %d err\n",
			s.StatusGlyph(HealthOK), m.pulse.Running,
			s.StatusGlyph(HealthDegraded), m.pulse.Degraded,
			s.StatusGlyph(HealthError), m.pulse.Failed,
		)
		for _, cp := range m.pulse.Containers {
			if !cp.Healthy {
				unhealthy++
			}
			for _, a := range cp.Anomalies {
				fmt.Fprintf(&b, "%s %s: %s\n", s.StatusGlyph(HealthError), s.Selected.Render(cp.Name), s.Text.Render(a))
			}
			if !cp.Healthy && len(cp.Anomalies) == 0 && cp.ErrorCount > 0 {
				fmt.Fprintf(&b, "%s %s: %d error logs\n", s.StatusGlyph(HealthDegraded), s.Selected.Render(cp.Name), cp.ErrorCount)
			}
		}
	}
	if unhealthy == 0 && b.Len() == 0 {
		b.WriteString(s.StatusBadge(HealthOK, GlyphOK) + " " + s.Muted.Render(m.tr().NoAnomalies))
	}
	bodyRows := max(1, h-2)
	contentW := max(1, w-4)
	wrapped := wrapBody(strings.TrimRight(b.String(), "\n"), contentW)
	borderColor := ColorSecondary
	if m.focus == FocusProcesses {
		borderColor = ColorFocus
	}
	return renderBox(boxSpec{
		Width:       w,
		Height:      h,
		BorderColor: borderColor,
		TopTitle:    "Processes",
		Body:        scrollLines(wrapped, m.procScroll, bodyRows),
		FootBadges:  []string{fmt.Sprintf("%d/%d unhealthy", unhealthy, len(m.containers))},
	})
}

func scrollLines(body string, offset, rows int) string {
	if offset <= 0 || body == "" {
		return body
	}
	lines := strings.Split(body, "\n")
	maxOff := max(0, len(lines)-max(1, rows))
	if offset > maxOff {
		offset = maxOff
	}
	return strings.Join(lines[offset:], "\n")
}

func (m Model) connGlyph(c ConnState) string {
	switch c {
	case ConnUp:
		return m.styles.StatusBadge(HealthOK, GlyphOK)
	case ConnDown:
		return m.styles.StatusBadge(HealthError, GlyphDown)
	default:
		return m.styles.StatusBadge(HealthDegraded, GlyphDegraded)
	}
}

// renderList renders the active resource list in a scrolling window of
// `rows` lines and `w` columns.
func (m Model) renderList(w, rows int) string {
	s := m.styles
	tr := m.tr()
	n := m.itemCount()
	if n == 0 {
		if m.docker == ConnDown {
			return s.StatusBadge(HealthError, GlyphDown) + " " + s.Err.Render(tr.DockerDown)
		}
		if m.docker == ConnUnknown {
			return s.StatusGlyph(HealthInfo) + " " + s.Muted.Render(tr.Loading)
		}
		if m.filterQuery != "" {
			return s.Muted.Render("(no matches)")
		}
		return s.Muted.Render(tr.Empty)
	}
	rows = max(1, rows)
	start := 0
	if m.cursor >= rows {
		start = m.cursor - rows + 1
	}
	end := min(n, start+rows)
	fcs := m.filteredContainers()

	var b strings.Builder
	for i := start; i < end; i++ {
		glyph, label := m.listRow(i)
		glyphW := lipgloss.Width(glyph)
		label = truncate(label, max(1, w-glyphW-4))
		var rowStr string
		if i == m.cursor {
			rowStr = s.Title.Render("> ") + glyph + " " + s.Selected.Render(label)
		} else {
			rowStr = "  " + glyph + " " + s.Text.Render(label)
		}
		if m.view == ViewContainers && i > 0 && i-1 < len(fcs) {
			rowStr = zone.Mark(fmt.Sprintf("container-%s", fcs[i-1].ID), rowStr)
		} else {
			rowStr = zone.Mark(fmt.Sprintf("row-%d", i), rowStr)
		}
		b.WriteString(rowStr)
		if i < end-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// listRow returns the status badge and plain-text label for row i of the
// active view (labels must stay unstyled so truncate() is ANSI-safe).
func (m Model) listRow(i int) (string, string) {
	s := m.styles
	switch m.view {
	case ViewNetworks:
		n := m.filteredNetworks()[i]
		return s.StatusBadge(HealthInfo, " NET "), n.Name + " (" + n.Driver + ")"
	case ViewVolumes:
		return s.StatusBadge(HealthInfo, " VOL "), m.filteredVolumes()[i].Name
	case ViewImages:
		return s.StatusBadge(HealthInfo, " IMG "), m.filteredImages()[i].DisplayName()
	default:
		if i == 0 {
			return s.StatusBadge(HealthInfo, " ALL "), "General"
		}
		c := m.filteredContainers()[i-1]
		label := c.Name
		if c.ComposeProject != "" {
			label = "[" + c.ComposeProject + "] " + c.Name
		}
		h := containerHealth(c)
		if h == HealthError {
			return s.StatusBadge(HealthError, GlyphDown), label
		}
		return s.StatusGlyph(h), label
	}
}

// truncate shortens plain text to at most w visual terminal columns, adding an ellipsis.
func truncate(str string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(str) <= w {
		return str
	}
	if w == 1 {
		return "…"
	}
	target := w - 1
	used := 0
	var b strings.Builder
	for _, r := range str {
		rw := lipgloss.Width(string(r))
		if used+rw > target {
			break
		}
		b.WriteRune(r)
		used += rw
	}
	b.WriteRune('…')
	return b.String()
}

func (m Model) renderHelp() string {
	s := m.styles
	tr := m.tr()
	modalW := min(62, max(24, m.width-10))
	compact := m.height < 22
	var b strings.Builder

	b.WriteString(s.Title.Render(truncate(tr.HelpTitle, modalW)))
	if compact {
		b.WriteByte('\n')
	} else {
		b.WriteString("\n\n")
	}

	if m.focus == FocusCommand {
		b.WriteString(s.Key.Render(tr.HelpPromptLabel) + m.input.View())
		if compact {
			b.WriteByte('\n')
		} else {
			b.WriteString("\n\n")
		}
	}

	b.WriteString(m.sectionDivider(tr.HelpAvailTitle, modalW) + "\n")
	matches := Suggest(m.input.Value())
	matchSet := make(map[string]bool, len(matches))
	for _, u := range matches {
		matchSet[u] = true
	}

	var avail []string
	for _, c := range commandTable {
		cmdName := firstField(c.Usage)
		var item string
		if m.focus == FocusCommand && m.input.Value() != "" && m.input.Value() != "/" && matchSet[c.Usage] {
			item = s.StatusBadge(HealthInfo, " "+cmdName+" ")
		} else {
			item = s.Key.Render(cmdName)
		}
		avail = append(avail, zone.Mark("cmd-"+c.Names[0], item))
	}
	b.WriteString(wrapBody("  "+strings.Join(avail, s.Muted.Render("  ·  ")), modalW) + "\n")
	if !compact {
		b.WriteByte('\n')
	}

	b.WriteString(m.sectionDivider(tr.HelpDescTitle, modalW) + "\n")
	usageW := min(22, max(12, modalW/3))
	keyW := 7
	sumW := max(8, modalW-usageW-keyW-6)
	for _, c := range commandTable {
		key := c.Key
		if key == "" {
			key = "-"
		}
		usageStyle := s.Selected
		if m.focus == FocusCommand && m.input.Value() != "" && m.input.Value() != "/" && !matchSet[c.Usage] {
			usageStyle = s.Muted
		}
		fmt.Fprintf(&b, "  %s  %s  %s\n",
			usageStyle.Render(fmt.Sprintf("%-*s", usageW, truncate(c.Usage, usageW))),
			s.Warn.Render(fmt.Sprintf("%-*s", keyW, key)),
			s.Text.Render(truncate(c.Summary, sumW)))
	}
	if !compact {
		b.WriteByte('\n')
	}
	if m.focus == FocusCommand {
		b.WriteString(s.Muted.Render(truncate(tr.HelpFooterCmd, modalW)))
	} else {
		b.WriteString(s.Muted.Render(truncate(tr.HelpFooterAny, modalW)))
	}
	overlayStyle := s.Overlay
	maxBodyRows := max(1, m.height-4)
	if compact {
		overlayStyle = s.Overlay.Padding(0, 1)
		maxBodyRows = max(1, m.height-2)
	}
	contentLines := strings.Split(b.String(), "\n")
	if len(contentLines) > maxBodyRows {
		contentLines = contentLines[:maxBodyRows]
	}
	return overlayStyle.Render(strings.Join(contentLines, "\n"))
}

// humanBytes formats a byte count compactly (e.g. "4.2MB").
func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%dB", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%cB", float64(n)/float64(div), "KMGTPE"[exp])
}
