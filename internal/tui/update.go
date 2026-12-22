package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"

	"github.com/CarlosArguelloDev/okshield/internal/docker"
	"github.com/CarlosArguelloDev/okshield/internal/summarizer"
)

// Update handles messages. It never blocks: any I/O is delegated to tea.Cmd.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.input.Width = max(10, msg.Width-8)
		return m, nil

	case memTickMsg:
		m.memAlloc = msg.alloc
		return m, sampleMem()

	case refreshTickMsg:
		var cmds []tea.Cmd
		cmds = append(cmds, scheduleRefresh(m.refreshInterval))
		if !m.resourcesInFlight && m.api != nil {
			m.resourcesInFlight = true
			cmds = append(cmds, fetchResources(m.ctx, m.api))
		}
		if !m.detailInFlight && !m.logFollow {
			if cmd := m.detailCmd(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		return m, tea.Batch(cmds...)

	case dockerEventMsg:
		if !msg.ok {
			return m, nil
		}
		var cmds []tea.Cmd
		if m.eventCh != nil {
			cmds = append(cmds, waitDockerEvent(m.eventCh))
		}
		if !m.resourcesInFlight && m.api != nil {
			m.resourcesInFlight = true
			cmds = append(cmds, fetchResources(m.ctx, m.api))
		}
		if sel, ok := m.selectedContainer(); ok && msg.event.Type == "container" && msg.event.ActorID == sel.ID && !m.detailInFlight {
			if cmd := m.detailCmd(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		return m, tea.Batch(cmds...)

	case logEntryMsg:
		if msg.seq != m.logStreamSeq {
			return m, nil
		}
		if !msg.ok {
			m.stopLogStream()
			m.status = "log stream ended"
			return m, nil
		}
		m.logs = append(m.logs, msg.entry.Line)
		if len(m.logs) > docker.MaxLogLines {
			m.logs = m.logs[len(m.logs)-docker.MaxLogLines:]
		}
		m.clusters = summarizer.ClusterLogs(m.logs)
		if m.tab == TabLogs {
			m.mainScroll = m.maxMainScroll()
		}
		return m, waitLogEntry(msg.seq, m.logCh)

	case metricsTickMsg:
		if m.metricsInFlight {
			return m, scheduleMetrics(m.metricsInterval)
		}
		return m, tea.Batch(scheduleMetrics(m.metricsInterval), m.metricsCmd())

	case metricsSampleMsg:
		if msg.seq == m.metricsSeq || m.metricsSeq == 0 {
			m.metricsInFlight = false
		}
		if msg.err == nil && (msg.seq == m.metricsSeq || m.metricsSeq == 0) {
			m.recordMetrics(msg.id, msg.stats, msg.at)
			if c, ok := m.selectedContainer(); (ok && c.ID == msg.id) || !ok {
				m.stats = msg.stats
			}
		}
		return m, nil

	case resourcesMsg:
		m.resourcesInFlight = false
		return m.applyResources(msg)

	case detailMsg:
		if msg.seq != 0 && msg.seq != m.detailSeq {
			return m, nil
		}
		m.detailInFlight = false
		if c, ok := m.selectedContainer(); ok && c.ID == msg.id {
			m.detail, m.detailErr = msg.detail, msg.err
			m.topTitles, m.topRows = msg.topTitles, msg.topRows
			if !m.logFollow {
				m.logs, m.clusters = msg.logs, msg.clusters
			}
		}
		return m, nil

	case pulseMsg:
		if msg.err != nil {
			m.status = "/whatsup error: " + msg.err.Error()
			return m, nil
		}
		m.pulse = msg.report
		m.hasPulse = true
		m.status = fmt.Sprintf("/whatsup ready · %d ok · %d warn · %d err · %d stop",
			msg.report.Running, msg.report.Degraded, msg.report.Failed, msg.report.Stopped)
		if msg.partialErrors > 0 {
			m.status += fmt.Sprintf(" (%d partial errors)", msg.partialErrors)
		}
		return m, nil

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			m.cancelSelectionRequests()
			return m, tea.Quit
		}
		if m.showHelp {
			m.showHelp = false
			return m, nil
		}
		if m.focus == FocusCommand {
			return m.updateCommandBar(msg)
		}
		if m.focus == FocusFilter {
			return m.updateFilterBar(msg)
		}
		if m.pendingConfirm != "" {
			return m.updateConfirmKey(msg)
		}
		return m.updateNavigation(msg)

	case tea.MouseMsg:
		return m.updateMouse(msg)

	case clipboardCopiedMsg:
		m.toastSeq++
		seq := m.toastSeq
		if msg.err != nil {
			m.toast = IconClose + " copy failed: " + truncate(msg.err.Error(), 28)
			m.flashBtn = ""
		} else {
			m.toast = "✓ Copied: " + truncate(msg.label, 32)
			m.flashBtn = msg.btnID
		}
		m.status = m.toast
		return m, tea.Tick(toastDuration, func(time.Time) tea.Msg {
			return clipboardClearMsg{seq: seq}
		})

	case clipboardClearMsg:
		if msg.seq == m.toastSeq {
			m.toast = ""
			m.flashBtn = ""
		}
		return m, nil

	case dockerActionMsg:
		m.toastSeq++
		seq := m.toastSeq
		m.flashBtn = msg.btnID
		if msg.err != nil {
			m.toast = IconClose + " " + truncate(msg.err.Error(), 32)
		} else {
			m.toast = IconCheck + " " + truncate(msg.label, 32)
		}
		m.status = m.toast
		var cmds []tea.Cmd
		if !m.resourcesInFlight && m.api != nil {
			m.resourcesInFlight = true
			cmds = append(cmds, fetchResources(m.ctx, m.api))
		}
		cmds = append(cmds, m.detailCmd(), tea.Tick(toastDuration, func(time.Time) tea.Msg {
			return clipboardClearMsg{seq: seq}
		}))
		return m, tea.Batch(cmds...)
	}
	return m, nil
}

func (m Model) updateConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		actID := m.pendingConfirm
		m.pendingConfirm = ""
		m.pendingLabel = ""
		return m.triggerAction(actID)
	case "n", "N", "esc":
		m.pendingConfirm = ""
		m.pendingLabel = ""
		m.status = "action cancelled"
		return m, nil
	case "left", "h":
		if m.pendingConfirm == "act-disconnect" && m.view == ViewNetworks {
			nets := m.filteredNetworks()
			if m.cursor >= 0 && m.cursor < len(nets) {
				attached := m.networkContainers(nets[m.cursor])
				if len(attached) > 1 {
					m.disconnectIdx = (m.disconnectIdx + len(attached) - 1) % len(attached)
				}
			}
		}
	case "right", "l":
		if m.pendingConfirm == "act-disconnect" && m.view == ViewNetworks {
			nets := m.filteredNetworks()
			if m.cursor >= 0 && m.cursor < len(nets) {
				attached := m.networkContainers(nets[m.cursor])
				if len(attached) > 1 {
					m.disconnectIdx = (m.disconnectIdx + 1) % len(attached)
				}
			}
		}
	}
	return m, nil
}

func (m Model) updateFilterBar(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.filterInput.Reset()
		m.filterInput.Blur()
		m.filterQuery = ""
		m.focus = FocusSidebar
		m.cursor = 0
		m.clampCursor()
		m.status = "filter cleared"
		return m, nil
	case "enter":
		m.filterInput.Blur()
		m.filterQuery = strings.TrimSpace(m.filterInput.Value())
		m.focus = FocusSidebar
		m.cursor = 0
		m.clampCursor()
		if m.filterQuery != "" {
			m.status = "filter: " + m.filterQuery
		} else {
			m.status = "filter cleared"
		}
		return m, m.detailCmd()
	}
	var c tea.Cmd
	m.filterInput, c = m.filterInput.Update(msg)
	m.filterQuery = strings.TrimSpace(m.filterInput.Value())
	m.cursor = 0
	m.clampCursor()
	return m, c
}

func (m *Model) startFollowForSelected() tea.Cmd {
	c, ok := m.selectedContainer()
	if !ok {
		return nil
	}
	streamAPI, ok := m.api.(LogStreamAPI)
	if !ok {
		m.status = "live log stream unavailable"
		return nil
	}
	m.stopLogStream()
	ctx, cancel := context.WithCancel(m.ctx)
	ch := make(chan docker.LogEntry, 64)
	m.logStreamSeq++
	m.logStreamCancel = cancel
	m.logCh = ch
	m.logFollow = true
	m.logs = nil
	m.clusters = nil
	m.status = "following logs: " + c.Name
	startLogStream(ctx, streamAPI, c.ID, 100, m.logTimestamps, ch)
	return waitLogEntry(m.logStreamSeq, ch)
}

func (m Model) updateCommandBar(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.input.Reset()
		m.input.Blur()
		m.focus = FocusSidebar
		return m, nil
	case "enter":
		cmd := ParseCommand(m.input.Value())
		m.input.Reset()
		m.input.Blur()
		m.focus = FocusSidebar
		return m.dispatch(cmd)
	case "tab":
		if s := Suggest(m.input.Value()); len(s) == 1 {
			m.input.SetValue(firstField(s[0]) + " ")
			m.input.CursorEnd()
		}
		return m, nil
	}
	var c tea.Cmd
	m.input, c = m.input.Update(msg)
	return m, c
}

func (m Model) updateNavigation(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		m.cancelSelectionRequests()
		return m, tea.Quit
	case "/", ":":
		m.focus = FocusCommand
		m.input.SetValue("/")
		m.input.CursorEnd()
		return m, m.input.Focus()
	case "f":
		m.focus = FocusFilter
		m.filterInput.SetValue(m.filterQuery)
		m.filterInput.CursorEnd()
		return m, m.filterInput.Focus()
	case "e":
		if m.tab == TabLogs {
			switch m.logLevel {
			case "":
				m.logLevel = summarizer.SevError
			case summarizer.SevError:
				m.logLevel = summarizer.SevWarn
			case summarizer.SevWarn:
				m.logLevel = summarizer.SevInfo
			default:
				m.logLevel = ""
			}
			m.mainScroll = 0
			if m.logLevel == "" {
				m.status = "log level: ALL"
			} else {
				m.status = "log level: " + m.logLevel
			}
			return m, nil
		}
	case "F":
		if m.tab == TabLogs {
			if m.logFollow {
				m.stopLogStream()
				m.status = "log follow stopped"
				return m, m.detailCmd()
			}
			return m, m.startFollowForSelected()
		}
	case "t":
		if m.tab == TabLogs {
			m.logTimestamps = !m.logTimestamps
			if m.logFollow {
				return m, m.startFollowForSelected()
			}
			if m.logTimestamps {
				m.status = "log timestamps enabled (follow mode)"
			} else {
				m.status = "log timestamps disabled"
			}
			return m, nil
		}
	case "?":
		return m.dispatch(Command{Kind: CmdWhatsup, Name: "whatsup"})
	case "m", " ":
		if m.tab == TabMetrics {
			m.metricKind = (m.metricKind + 1) % metricKindCount
			return m, nil
		}
	case "y":
		return m.copyCurrentShortcut()
	case "r":
		if c, ok := m.selectedContainer(); ok && c.State == "running" {
			return m.triggerAction("act-restart")
		}
	case "s":
		if c, ok := m.selectedContainer(); ok {
			if c.State == "running" || c.State == "paused" {
				return m.triggerAction("act-stop")
			}
			return m.triggerAction("act-start")
		}
	case "p":
		if c, ok := m.selectedContainer(); ok {
			if c.State == "running" {
				return m.triggerAction("act-pause")
			}
			if c.State == "paused" {
				return m.triggerAction("act-unpause")
			}
		}
	case "x":
		if c, ok := m.selectedContainer(); ok && c.State == "running" {
			return m.triggerAction("act-shell")
		}
	case "d":
		if m.readOnly {
			return m.triggerAction("act-rm")
		}
		if c, ok := m.selectedContainer(); ok {
			lbl := "Rm " + c.Name
			if c.State == "running" || c.State == "paused" {
				lbl = "Force Rm running " + c.Name
			}
			m.pendingConfirm = "act-rm"
			m.pendingLabel = lbl
			m.focus = FocusMetadata
			return m, nil
		}
	case "1":
		return m.dispatch(Command{Kind: CmdContainers})
	case "2":
		return m.dispatch(Command{Kind: CmdNetworks})
	case "3":
		return m.dispatch(Command{Kind: CmdVolumes})
	case "4":
		return m.dispatch(Command{Kind: CmdImages})
	case "tab":
		m.focus = Focus((int(m.focus) + 1) % focusPaneCount)
	case "shift+tab":
		m.focus = Focus((int(m.focus) + focusPaneCount - 1) % focusPaneCount)
	case "left", "h":
		if m.focus == FocusMetadata {
			_, specs := m.contextActions()
			if len(specs) > 0 {
				m.actionCursor = (m.actionCursor + len(specs) - 1) % len(specs)
			}
			return m, nil
		}
		if m.tab == TabLogs && m.logFollow {
			m.stopLogStream()
		}
		m.tab = (m.tab + tabCount - 1) % tabCount
		m.mainScroll = 0
	case "right", "l":
		if m.focus == FocusMetadata {
			_, specs := m.contextActions()
			if len(specs) > 0 {
				m.actionCursor = (m.actionCursor + 1) % len(specs)
			}
			return m, nil
		}
		if m.tab == TabLogs && m.logFollow {
			m.stopLogStream()
		}
		m.tab = (m.tab + 1) % tabCount
		m.mainScroll = 0
	case "enter":
		if m.focus == FocusMetadata {
			_, specs := m.contextActions()
			if len(specs) > 0 {
				sp := specs[clampInt(m.actionCursor, 0, len(specs)-1)]
				if sp.destructive {
					m.pendingConfirm = sp.id
					m.pendingLabel = sp.confirmLabel
					return m, nil
				}
				return m.triggerAction(sp.id)
			}
			return m, nil
		}
		m.focus = FocusMain
	case "up", "k":
		switch m.focus {
		case FocusMain:
			if m.tab == TabMetrics {
				m.metricKind = (m.metricKind + metricKindCount - 1) % metricKindCount
			} else if m.mainScroll > 0 {
				m.mainScroll--
			}
		case FocusProcesses:
			if m.procScroll > 0 {
				m.procScroll--
			}
		case FocusMetadata:
			if m.metaScroll > 0 {
				m.metaScroll--
			}
		default:
			if m.cursor > 0 {
				m.cursor--
				m.resetSelectionState()
				return m, tea.Batch(m.detailCmd(), m.metricsCmd())
			}
		}
	case "down", "j":
		switch m.focus {
		case FocusMain:
			if m.tab == TabMetrics {
				m.metricKind = (m.metricKind + 1) % metricKindCount
			} else if maxOff := m.maxMainScroll(); m.mainScroll < maxOff {
				m.mainScroll++
			}
		case FocusProcesses:
			if m.procScroll < max(0, len(m.containers)+2) {
				m.procScroll++
			}
		case FocusMetadata:
			if m.metaScroll < 5 {
				m.metaScroll++
			}
		default:
			if m.cursor < m.itemCount()-1 {
				m.cursor++
				m.resetSelectionState()
				return m, tea.Batch(m.detailCmd(), m.metricsCmd())
			}
		}
	}
	return m, nil
}

func (m Model) copyCurrentShortcut() (tea.Model, tea.Cmd) {
	if m.tab == TabLogs && len(m.clusters) > 0 {
		var b strings.Builder
		for i, cl := range m.clusters {
			if i > 0 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(&b, "[%s] x%d: %s", cl.Severity, cl.Count, cl.Template)
		}
		return m, copyToClipboard(b.String(), fmt.Sprintf("%d patterns", len(m.clusters)), "copy-logs-dedup")
	}
	targets := m.metaCopyTargets()
	if len(targets) == 0 {
		return m, nil
	}
	t := targets[0]
	return m, copyToClipboard(t.value, t.label, "copy-meta-"+t.key)
}

func (m *Model) resetSelectionState() {
	m.stopLogStream()
	m.mainScroll = 0
	m.metaScroll = 0
	m.actionCursor = 0
	m.disconnectIdx = 0
	m.pendingConfirm = ""
	m.pendingLabel = ""
	m.detailErr = nil
	m.logs = nil
	m.clusters = nil
	m.topTitles = nil
	m.topRows = nil
}

func (m Model) analyzeOpts() summarizer.AnalyzeOptions {
	return summarizer.AnalyzeOptions{
		MaxClusters:  5,
		CPUThreshold: m.cpuThreshold,
		MemThreshold: m.memThreshold,
	}
}

// applyResources stores a fresh snapshot without starting extra refresh loops.
func (m Model) applyResources(msg resourcesMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.docker = ConnDown
		m.status = "docker: " + msg.err.Error()
		return m, nil
	}
	prev, hadPrev := m.selectedContainer()
	first := m.docker != ConnUp
	m.docker = ConnUp
	m.containers, m.networks, m.volumes, m.images = msg.containers, msg.networks, msg.volumes, msg.images

	if hadPrev {
		for i, c := range m.filteredContainers() {
			if c.ID == prev.ID {
				m.cursor = i + 1
				break
			}
		}
	}
	m.clampCursor()

	if first {
		m.status = fmt.Sprintf("docker connected · %d containers", len(m.containers))
		return m, tea.Batch(m.detailCmd(), m.metricsCmd(), runPulseWithOptions(m.ctx, m.api, m.containers, m.pulseTimeout, m.analyzeOpts()))
	}
	return m, nil
}

// dispatch executes a parsed command asynchronously.
func (m Model) dispatch(c Command) (tea.Model, tea.Cmd) {
	switch c.Kind {
	case CmdWhatsup:
		m.stopLogStream()
		m.tab = TabSummary
		m.status = "running deterministic summary (/whatsup)…"
		return m, runPulseWithOptions(m.ctx, m.api, m.containers, m.pulseTimeout, m.analyzeOpts())
	case CmdContainers, CmdNetworks, CmdVolumes, CmdImages:
		m.view = View(c.Kind - CmdContainers)
		m.cursor = 0
		m.focus = FocusSidebar
		m.resetSelectionState()
		m.clampCursor()
		m.status = "view: " + m.view.String()
		return m, m.detailCmd()
	case CmdFilter:
		q := strings.TrimSpace(strings.Join(c.Args, " "))
		m.filterQuery = q
		m.filterInput.SetValue(q)
		m.cursor = 0
		m.clampCursor()
		if q == "" {
			m.status = "filter cleared"
		} else {
			m.status = "filter: " + q
		}
		return m, m.detailCmd()
	case CmdHelp:
		m.showHelp = true
	case CmdQuit:
		m.cancelSelectionRequests()
		return m, tea.Quit
	default:
		if c.Raw == "" || c.Raw == "/" {
			return m, nil
		}
		m.status = fmt.Sprintf("unknown command: %q (use /help)", c.Raw)
	}
	return m, nil
}

func firstField(s string) string {
	for i, r := range s {
		if r == ' ' {
			return s[:i]
		}
	}
	return s
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := 1
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			n++
		}
	}
	return n
}

func (m Model) maxMainScroll() int {
	botH := bottomH
	if m.height < 20 {
		botH = max(5, m.height/3)
	}
	bodyRows := max(1, max(6, m.height-botH-statusH)-4)
	_, _, inspectorW := m.topColumnWidths()
	body := m.inspectorBody(bodyRows)
	if m.tab != TabMetrics {
		body = wrapBody(body, max(1, inspectorW-4))
	}
	return max(0, countLines(body)-bodyRows)
}

func (m Model) updateMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		return m.handleMouseWheel(msg)
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}

	if m.showHelp || m.focus == FocusCommand {
		for _, c := range commandTable {
			if zone.Get("cmd-" + c.Names[0]).InBounds(msg) {
				m.showHelp = false
				if m.focus == FocusCommand {
					m.input.Reset()
					m.input.Blur()
					m.focus = FocusSidebar
				}
				return m.dispatch(Command{Kind: c.Kind, Name: c.Names[0]})
			}
		}
		if m.showHelp {
			m.showHelp = false
			return m, nil
		}
		m.input.Reset()
		m.input.Blur()
		m.focus = FocusSidebar
		return m, nil
	}

	for i := View(0); i <= ViewImages; i++ {
		if zone.Get(fmt.Sprintf("view-%d", i)).InBounds(msg) {
			return m.dispatch(Command{Kind: CmdContainers + CommandKind(i)})
		}
	}

	switch {
	case zone.Get("action-whatsup").InBounds(msg):
		return m.dispatch(Command{Kind: CmdWhatsup, Name: "whatsup"})
	case zone.Get("action-command").InBounds(msg):
		m.focus = FocusCommand
		m.input.SetValue("/")
		m.input.CursorEnd()
		return m, m.input.Focus()
	case zone.Get("action-quit").InBounds(msg):
		m.cancelSelectionRequests()
		return m, tea.Quit
	}

	for t := Tab(0); t < tabCount; t++ {
		if zone.Get(fmt.Sprintf("tab-%d", t)).InBounds(msg) {
			if m.tab == TabLogs && t != TabLogs && m.logFollow {
				m.stopLogStream()
			}
			m.tab = t
			m.mainScroll = 0
			m.focus = FocusMain
			return m, nil
		}
	}

	if m.tab == TabMetrics {
		for k := MetricKind(0); k < metricKindCount; k++ {
			if zone.Get(fmt.Sprintf("metric-%d", k)).InBounds(msg) {
				m.metricKind = k
				m.focus = FocusMain
				return m, nil
			}
		}
	}

	if m.view == ViewContainers {
		for i, c := range m.filteredContainers() {
			if zone.Get(fmt.Sprintf("container-%s", c.ID)).InBounds(msg) {
				m.cursor = i + 1
				m.focus = FocusSidebar
				m.resetSelectionState()
				return m, tea.Batch(m.detailCmd(), m.metricsCmd())
			}
		}
	}

	for i := 0; i < m.itemCount(); i++ {
		if zone.Get(fmt.Sprintf("row-%d", i)).InBounds(msg) {
			m.cursor = i
			m.focus = FocusSidebar
			m.resetSelectionState()
			return m, tea.Batch(m.detailCmd(), m.metricsCmd())
		}
	}

	if m.pendingConfirm != "" {
		if zone.Get("act-confirm").InBounds(msg) {
			actID := m.pendingConfirm
			m.pendingConfirm = ""
			m.pendingLabel = ""
			return m.triggerAction(actID)
		}
		if zone.Get("act-cancel").InBounds(msg) {
			m.pendingConfirm = ""
			m.pendingLabel = ""
			return m, nil
		}
	} else {
		_, specs := m.contextActions()
		for _, sp := range specs {
			if zone.Get(sp.id).InBounds(msg) {
				m.focus = FocusMetadata
				if sp.destructive {
					m.pendingConfirm = sp.id
					m.pendingLabel = sp.confirmLabel
					return m, nil
				}
				return m.triggerAction(sp.id)
			}
		}
	}

	if m.tab == TabLogs {
		if zone.Get("copy-logs-dedup").InBounds(msg) && len(m.clusters) > 0 {
			var b strings.Builder
			for i, cl := range m.clusters {
				if i > 0 {
					b.WriteByte('\n')
				}
				fmt.Fprintf(&b, "[%s] x%d: %s", cl.Severity, cl.Count, cl.Template)
			}
			m.focus = FocusMain
			return m, copyToClipboard(b.String(), fmt.Sprintf("%d patterns", len(m.clusters)), "copy-logs-dedup")
		}
		if zone.Get("copy-logs-raw").InBounds(msg) && len(m.logs) > 0 {
			m.focus = FocusMain
			return m, copyToClipboard(strings.Join(m.logs, "\n"), fmt.Sprintf("%d log lines", len(m.logs)), "copy-logs-raw")
		}
	}

	for _, t := range m.metaCopyTargets() {
		zoneID := "copy-meta-" + t.key
		if zone.Get(zoneID).InBounds(msg) {
			return m, copyToClipboard(t.value, t.label, zoneID)
		}
	}

	if m.tab == TabSummary || m.tab == TabLogs {
		for i, cl := range m.visibleClusters() {
			zoneID := fmt.Sprintf("cluster-%d", i)
			if zone.Get(zoneID).InBounds(msg) {
				text := cl.Sample
				if text == "" {
					text = cl.Template
				}
				m.focus = FocusMain
				return m, copyToClipboard(text, truncate(cl.Template, 32), zoneID)
			}
		}
	}

	switch {
	case zone.Get(zonePaneSidebar).InBounds(msg), zone.Get(zonePaneBrowser).InBounds(msg):
		m.focus = FocusSidebar
	case zone.Get(zonePaneInspector).InBounds(msg):
		m.focus = FocusMain
	case zone.Get(zonePaneProcesses).InBounds(msg):
		m.focus = FocusProcesses
	case zone.Get(zonePaneMetadata).InBounds(msg):
		m.focus = FocusMetadata
	}
	return m, nil
}

func (m Model) handleMouseWheel(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	up := msg.Button == tea.MouseButtonWheelUp

	if zone.Get(zonePaneBrowser).InBounds(msg) || zone.Get(zonePaneSidebar).InBounds(msg) {
		if up && m.cursor > 0 {
			m.cursor--
			m.resetSelectionState()
			return m, tea.Batch(m.detailCmd(), m.metricsCmd())
		}
		if !up && m.cursor < m.itemCount()-1 {
			m.cursor++
			m.resetSelectionState()
			return m, tea.Batch(m.detailCmd(), m.metricsCmd())
		}
		return m, nil
	}

	if zone.Get(zonePaneProcesses).InBounds(msg) {
		if up && m.procScroll > 0 {
			m.procScroll--
		} else if !up && m.procScroll < max(0, len(m.containers)+2) {
			m.procScroll++
		}
		return m, nil
	}

	if zone.Get(zonePaneMetadata).InBounds(msg) {
		if up && m.metaScroll > 0 {
			m.metaScroll--
		} else if !up && m.metaScroll < 5 {
			m.metaScroll++
		}
		return m, nil
	}

	if m.tab == TabMetrics {
		if up {
			m.metricKind = (m.metricKind + metricKindCount - 1) % metricKindCount
		} else {
			m.metricKind = (m.metricKind + 1) % metricKindCount
		}
		return m, nil
	}

	if up {
		if m.mainScroll > 0 {
			m.mainScroll--
		}
	} else if maxOff := m.maxMainScroll(); m.mainScroll < maxOff {
		m.mainScroll++
	}
	return m, nil
}
