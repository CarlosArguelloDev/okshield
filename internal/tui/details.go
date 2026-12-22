package tui

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"

	"github.com/CarlosArguelloDev/okshield/internal/docker"
)

// kv renders aligned "key  value" rows for the details pane.
type kv struct {
	b *strings.Builder
	s Styles
}

func (k kv) row(key, val string) {
	if val == "" {
		val = "-"
	}
	pad := max(1, 15-lipgloss.Width(key))
	fmt.Fprintf(k.b, "%s%s %s\n", k.s.Muted.Render(key), strings.Repeat(" ", pad), k.s.Text.Render(val))
}

func (k kv) rowCopy(key, val, icon string) {
	if val == "" || val == "-" {
		k.row(key, "-")
		return
	}
	pad := max(1, 15-lipgloss.Width(key))
	fmt.Fprintf(k.b, "%s%s %s %s\n", k.s.Muted.Render(key), strings.Repeat(" ", pad), k.s.Text.Render(val), icon)
}

func (k kv) section(title string) {
	k.b.WriteString("\n" + k.s.Title.Render(title) + "\n")
}

// renderMetrics renders the dedicated Metrics tab with a large multi-row
// Unicode Braille chart and interactive metric selector (CPU, Memory, Net, Disk).
func (m Model) renderMetrics(bodyRows int) string {
	s := m.styles
	tr := m.tr()
	var b strings.Builder

	target, hasTarget := m.selectedContainer()
	if !hasTarget {
		for _, c := range m.containers {
			if c.State == "running" {
				target = c
				hasTarget = true
				break
			}
		}
		if !hasTarget && len(m.containers) > 0 {
			target = m.containers[0]
			hasTarget = true
		}
	}
	if !hasTarget {
		return s.Muted.Render(tr.MetricsNoContainers)
	}

	h := containerHealth(target)
	badge := s.StatusGlyph(h)
	if h == HealthError {
		badge = s.StatusBadge(HealthError, GlyphDown)
	}
	fmt.Fprintf(&b, "%s %s  %s\n",
		badge,
		s.Title.Render(tr.MetricsTitlePrefix+target.Name),
		s.Muted.Render(tr.MetricsSwitchHint),
	)

	// Metric selector pills.
	var pills []string
	for k := MetricKind(0); k < metricKindCount; k++ {
		label := tr.Metrics[k]
		var pill string
		if k == m.metricKind {
			pill = s.StatusBadge(HealthInfo, " ▸ "+label+" ")
		} else {
			pill = s.Muted.Render("[" + label + "]")
		}
		pills = append(pills, zone.Mark(fmt.Sprintf("metric-%d", k), pill))
	}
	b.WriteString(strings.Join(pills, "  ") + "\n\n")

	var cpuHist, memHist, netHist, diskHist []float64
	var rxRate, txRate float64
	if ser, ok := m.history[target.ID]; ok {
		cpuHist = ser.Samples(MetricCPU, make([]float64, 0, HistoryCapacity))
		memHist = ser.Samples(MetricMem, make([]float64, 0, HistoryCapacity))
		netHist = ser.Samples(MetricNet, make([]float64, 0, HistoryCapacity))
		diskHist = ser.Samples(MetricDisk, make([]float64, 0, HistoryCapacity))
		rxRate, txRate = ser.NetRates()
	}
	if len(cpuHist) == 0 && m.stats.CPUPercent > 0 {
		cpuHist = []float64{m.stats.CPUPercent}
		memHist = []float64{m.stats.MemPercent}
	}

	cpuCap := 100.0
	if m.detail.ID == target.ID && m.detail.NanoCPUs > 0 {
		cpuCap = (float64(m.detail.NanoCPUs) / 1e9) * 100.0
	} else if m.stats.OnlineCPUs > 0 {
		cpuCap = float64(m.stats.OnlineCPUs) * 100.0
	}

	var activeSeries []float64
	maxVal := 100.0
	chartStyle := s.Title
	switch m.metricKind {
	case MetricMem:
		activeSeries = memHist
		chartStyle = s.Key
	case MetricNet:
		activeSeries = netHist
		maxVal = maxSeriesVal(netHist, 1024.0)
		chartStyle = s.OK
	case MetricDisk:
		activeSeries = diskHist
		maxVal = maxSeriesVal(diskHist, 1024.0)
		chartStyle = s.Warn
	default:
		activeSeries = cpuHist
		peak := maxSeriesVal(cpuHist, cpuCap)
		maxVal = max(cpuCap, math.Ceil(peak/100.0)*100.0)
		chartStyle = s.Title
	}

	_, _, inspectorW := m.topColumnWidths()
	chartW := max(20, inspectorW-15)
	chartH := clampInt(bodyRows-10, 6, 12)

	rows := BrailleChart(activeSeries, chartW, chartH, maxVal)
	for r, line := range rows {
		yLabel := "         "
		tick := "│"
		switch {
		case r == 0:
			yLabel = FormatMetricAxis(m.metricKind, maxVal)
			tick = "┤"
		case r == chartH/2:
			yLabel = FormatMetricAxis(m.metricKind, maxVal*0.5)
			tick = "┤"
		case r == chartH-1:
			yLabel = FormatMetricAxis(m.metricKind, 0)
			tick = "┤"
		}
		fmt.Fprintf(&b, "%s %s%s\n",
			s.Muted.Render(yLabel),
			s.Muted.Render(tick),
			chartStyle.Render(line),
		)
	}
	xAxis := strings.Repeat(" ", 10) + "└" + strings.Repeat("─", chartW)
	b.WriteString(s.Muted.Render(xAxis) + "\n")
	spanSec := max(1, int(time.Duration(chartW)*m.metricsInterval/time.Second))
	spanLabel := fmt.Sprintf("-%ds", spanSec)
	timeSpan := max(2, chartW-len(spanLabel)-len(tr.MetricsNow))
	b.WriteString(s.Muted.Render(strings.Repeat(" ", 10)+spanLabel+strings.Repeat(" ", timeSpan)+tr.MetricsNow) + "\n\n")

	memLim := m.stats.MemLimit
	if memLim == 0 && m.detail.ID == target.ID && m.detail.MemoryLimit > 0 {
		memLim = uint64(m.detail.MemoryLimit)
	}

	k := kv{b: &b, s: s}
	k.row(metricCursor(m.metricKind == MetricCPU, "CPU Usage"), fmt.Sprintf("%s %5.1f%%  %s  %s",
		m.cpuBar.ViewAs(clamp01(m.stats.CPUPercent/cpuCap)),
		m.stats.CPUPercent,
		s.Title.Render(BrailleSparkline(cpuHist, 16, maxVal)),
		s.Muted.Render(fmt.Sprintf("throt:%d", m.stats.Throttled)),
	))
	k.row(metricCursor(m.metricKind == MetricMem, "Memory Usage"), fmt.Sprintf("%s %s / %s (%4.1f%%)  %s",
		m.memBar.ViewAs(clamp01(m.stats.MemPercent/100.0)),
		humanBytes(m.stats.MemUsage),
		humanBytes(memLim),
		m.stats.MemPercent,
		s.Key.Render(BrailleSparkline(memHist, 16, 100.0)),
	))
	k.row(metricCursor(m.metricKind == MetricNet, tr.Metrics[MetricNet]), fmt.Sprintf("↓ %s (%s/s) · ↑ %s (%s/s)  %s",
		humanBytes(m.stats.NetRxBytes),
		humanBytes(uint64(rxRate)),
		humanBytes(m.stats.NetTxBytes),
		humanBytes(uint64(txRate)),
		s.OK.Render(BrailleSparkline(netHist, 16, maxSeriesVal(netHist, 1024.0))),
	))
	k.row(metricCursor(m.metricKind == MetricDisk, tr.Metrics[MetricDisk]), fmt.Sprintf("%s %s · %s %s · PIDs %d  %s",
		tr.MetricsRead,
		humanBytes(m.stats.BlkReadBytes),
		tr.MetricsWrite,
		humanBytes(m.stats.BlkWriteBytes),
		m.stats.PIDs,
		s.Warn.Render(BrailleSparkline(diskHist, 16, maxSeriesVal(diskHist, 1024.0))),
	))
	return strings.TrimRight(b.String(), "\n")
}

func metricCursor(active bool, label string) string {
	if active {
		return "▸ " + label
	}
	return "  " + label
}

func maxSeriesVal(xs []float64, floor float64) float64 {
	m := floor
	for _, v := range xs {
		if v > m {
			m = v
		}
	}
	return m
}

// renderDetails renders the Details tab for the current selection.
func (m Model) renderDetails() string {
	if m.itemCount() == 0 {
		return m.styles.Muted.Render(m.tr().NoSelection)
	}
	var b strings.Builder
	k := kv{b: &b, s: m.styles}
	switch m.view {
	case ViewNetworks:
		m.networkDetails(k, m.filteredNetworks()[m.cursor])
	case ViewVolumes:
		m.volumeDetails(k, m.filteredVolumes()[m.cursor])
	case ViewImages:
		m.imageDetails(k, m.filteredImages()[m.cursor])
	default:
		if c, ok := m.selectedContainer(); ok {
			m.containerDetails(k, c)
		} else {
			m.generalDetails(k)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m Model) generalDetails(k kv) {
	s := m.styles
	tr := m.tr()
	k.b.WriteString(s.StatusBadge(HealthInfo, " ALL ") + " " + s.Title.Render(tr.GeneralSummaryTitle) + "\n")
	k.row("host", m.hostname)
	k.row(tr.GeneralContainers, strconv.Itoa(len(m.containers)))
	k.row(tr.GeneralNetworks, strconv.Itoa(len(m.networks)))
	k.row(tr.GeneralVolumes, strconv.Itoa(len(m.volumes)))
	k.row(tr.GeneralImages, strconv.Itoa(len(m.images)))

	if len(m.containers) > 0 {
		k.section(tr.Views[ViewContainers])
		for _, c := range m.containers {
			k.row(c.Name, c.Image+" · "+c.Status)
		}
	}
}

func (m Model) containerDetails(k kv, c docker.Container) {
	s := m.styles
	tr := m.tr()
	h := containerHealth(c)
	badge := s.StatusGlyph(h)
	if h == HealthError {
		badge = s.StatusBadge(HealthError, GlyphDown)
	}
	k.b.WriteString(badge + " " + s.Title.Render(c.Name) + " " + m.copyIcon("d-name") + s.Muted.Render("  "+c.ShortID()) + " " + m.copyIcon("d-id-short") + "\n")
	k.rowCopy("id", c.ShortID(), m.copyIcon("d-id-full"))
	k.rowCopy(tr.FieldImage, c.Image, m.copyIcon("d-image"))
	k.row(tr.FieldState, c.Status)

	d := m.detail
	if d.ID == c.ID {
		if d.OOMKilled {
			k.row("OOMKilled", s.StatusBadge(HealthError, GlyphError)+" "+tr.Yes)
		}
		if !d.Running && !d.StartedAt.IsZero() {
			k.row("exit code", strconv.Itoa(d.ExitCode))
		}
		if d.Error != "" {
			k.row("error", d.Error)
		}
		k.row(tr.FieldRestarts, fmt.Sprintf("%d (%s: %s)", d.RestartCount, tr.FieldPolicy, orDash(d.RestartPolicy)))
		if d.Health != "" {
			k.row("health", d.Health)
		}
		if d.Running && !d.StartedAt.IsZero() {
			k.row("uptime", time.Since(d.StartedAt).Truncate(time.Second).String())
		}
		k.row(tr.FieldRAMLimit, limitStr(d.MemoryLimit, humanBytes(uint64(d.MemoryLimit)), tr.NoLimit))
		k.row(tr.FieldCPULimit, limitStr(d.NanoCPUs, fmt.Sprintf("%.2f cpu", float64(d.NanoCPUs)/1e9), tr.NoLimit))
		if len(d.Cmd) > 0 {
			k.rowCopy("cmd", strings.Join(d.Cmd, " "), m.copyIcon("d-cmd"))
		} else {
			k.row("cmd", "")
		}
		k.row("env vars", strconv.Itoa(d.EnvCount))
	} else if m.detailErr != nil {
		k.row("inspect", s.Err.Render(m.detailErr.Error()))
	}

	if len(c.Ports) > 0 {
		k.section(tr.SectionPorts)
		for i, p := range c.Ports {
			icon := m.copyIcon(fmt.Sprintf("d-port-%d", i))
			if p.Public != 0 {
				k.b.WriteString(fmt.Sprintf("  %s:%d → %d/%s %s\n", orDash(p.IP), p.Public, p.Private, p.Proto, icon))
			} else {
				k.b.WriteString(fmt.Sprintf("  %d/%s (%s) %s\n", p.Private, p.Proto, tr.Unpublished, icon))
			}
		}
	}
	if len(c.Networks) > 0 {
		k.section(tr.SectionNetworks)
		for i, n := range c.Networks {
			k.rowCopy(n.Network, n.IP, m.copyIcon(fmt.Sprintf("d-ip-%d", i)))
		}
	}
	if len(c.Mounts) > 0 {
		k.section(tr.SectionMounts)
		for i, mt := range c.Mounts {
			src := mt.Source
			if mt.Type == "volume" && mt.Name != "" {
				src = mt.Name
			}
			mode := "rw"
			if !mt.RW {
				mode = "ro"
			}
			k.b.WriteString(fmt.Sprintf("  [%s] %s → %s (%s) %s\n", mt.Type, src, mt.Destination, mode, m.copyIcon(fmt.Sprintf("d-mount-%d", i))))
		}
	}

	if c.ComposeProject != "" || c.ComposeService != "" {
		k.section("Runtime")
		k.row("compose", strings.Trim(c.ComposeProject+" / "+c.ComposeService, " /"))
	}
	if d.ID == c.ID {
		if d.Entrypoint != nil || d.WorkingDir != "" || d.User != "" || d.LogDriver != "" {
			if c.ComposeProject == "" && c.ComposeService == "" {
				k.section("Runtime")
			}
			if len(d.Entrypoint) > 0 {
				k.row("entrypoint", strings.Join(d.Entrypoint, " "))
			}
			if d.WorkingDir != "" {
				k.row("workdir", d.WorkingDir)
			}
			if d.User != "" {
				k.row("user", d.User)
			}
			if d.LogDriver != "" {
				k.row("log driver", d.LogDriver)
			}
		}
		if len(d.HealthLog) > 0 {
			k.section("Healthcheck Log")
			for _, entry := range d.HealthLog {
				badge := s.OK.Render("exit=0")
				if entry.ExitCode != 0 {
					badge = s.Err.Render(fmt.Sprintf("exit=%d", entry.ExitCode))
				}
				k.b.WriteString(fmt.Sprintf("  [%s] %s\n", badge, s.Text.Render(orDash(entry.Output))))
			}
		}
		if len(m.topRows) > 0 {
			k.section("Processes")
			if len(m.topTitles) > 0 {
				k.b.WriteString("  " + s.Muted.Render(strings.Join(m.topTitles, "  ")) + "\n")
			}
			for _, row := range m.topRows {
				k.b.WriteString("  " + s.Text.Render(strings.Join(row, "  ")) + "\n")
			}
		}
		if len(d.EnvRedacted) > 0 {
			k.section(fmt.Sprintf("Environment (%d total)", d.EnvCount))
			limit := min(len(d.EnvRedacted), 16)
			for _, kvStr := range d.EnvRedacted[:limit] {
				k.b.WriteString("  " + s.Muted.Render(kvStr) + "\n")
			}
			if len(d.EnvRedacted) > limit {
				k.b.WriteString("  " + s.Muted.Render(fmt.Sprintf("… +%d more", d.EnvCount-limit)) + "\n")
			}
		}
		if len(d.Labels) > 0 {
			k.section("Labels")
			keys := make([]string, 0, len(d.Labels))
			for lk := range d.Labels {
				keys = append(keys, lk)
			}
			sort.Strings(keys)
			limit := min(len(keys), 8)
			for _, lk := range keys[:limit] {
				k.row(lk, d.Labels[lk])
			}
			if len(keys) > limit {
				k.b.WriteString("  " + s.Muted.Render(fmt.Sprintf("… +%d more labels", len(keys)-limit)) + "\n")
			}
		}
	}
}

func (m Model) networkDetails(k kv, n docker.Network) {
	tr := m.tr()
	k.b.WriteString(m.styles.StatusBadge(HealthInfo, " NET ") + " " + m.styles.Title.Render(n.Name) + " " + m.copyIcon("d-net-name") + "\n")
	k.row("driver", n.Driver)
	k.row("scope", n.Scope)
	k.row(tr.FieldInternal, strconv.FormatBool(n.Internal))
	for i, sn := range n.Subnets {
		k.rowCopy("subnet", sn.CIDR+"  gw "+orDash(sn.Gateway), m.copyIcon(fmt.Sprintf("d-subnet-%d", i)))
	}
	k.section(tr.ConnectedContainers)
	found := false
	for _, c := range m.containers {
		for _, a := range c.Networks {
			if a.Network == n.Name {
				k.row(c.Name, a.IP)
				found = true
			}
		}
	}
	if !found {
		k.b.WriteString(m.styles.Muted.Render(tr.None) + "\n")
	}
}

func (m Model) volumeDetails(k kv, v docker.Volume) {
	tr := m.tr()
	k.b.WriteString(m.styles.StatusBadge(HealthInfo, " VOL ") + " " + m.styles.Title.Render(v.Name) + " " + m.copyIcon("d-vol-name") + "\n")
	k.row("driver", v.Driver)
	k.row("scope", v.Scope)
	k.rowCopy("mountpoint", v.Mountpoint, m.copyIcon("d-vol-mp"))
	k.row(tr.FieldCreated, v.CreatedAt)
	k.section(tr.UsedBy)
	found := false
	for _, c := range m.containers {
		for _, mt := range c.Mounts {
			if mt.Type == "volume" && mt.Name == v.Name {
				k.row(c.Name, mt.Destination)
				found = true
			}
		}
	}
	if !found {
		k.b.WriteString(m.styles.Muted.Render(tr.OrphanVolume) + "\n")
	}
}

func (m Model) imageDetails(k kv, img docker.Image) {
	tr := m.tr()
	k.b.WriteString(m.styles.StatusBadge(HealthInfo, " IMG ") + " " + m.styles.Title.Render(img.DisplayName()) + " " + m.copyIcon("d-img-tag") + "\n")
	k.rowCopy("id", img.ShortID(), m.copyIcon("d-img-id"))
	k.row("size", humanBytes(uint64(max(0, img.Size))))
	if !img.Created.IsZero() {
		k.row(tr.FieldCreated, img.Created.Format("2006-01-02 15:04:05"))
	}
	if len(img.RepoTags) > 0 {
		k.section("Tags")
		for _, tag := range img.RepoTags {
			k.b.WriteString("  " + m.styles.Text.Render(tag) + "\n")
		}
	}
	k.section(tr.UsedBy)
	tagSet := make(map[string]bool, len(img.RepoTags))
	for _, tag := range img.RepoTags {
		tagSet[tag] = true
	}
	found := false
	for _, c := range m.containers {
		if (c.ImageID != "" && c.ImageID == img.ID) ||
			tagSet[c.Image] ||
			tagSet[c.Image+":latest"] ||
			c.Image == img.ID ||
			c.Image == img.ShortID() {
			k.row(c.Name, c.Status)
			found = true
		}
	}
	if !found {
		k.b.WriteString(m.styles.Muted.Render(tr.None) + "\n")
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func limitStr(v int64, formatted, noLimit string) string {
	if v <= 0 {
		return noLimit
	}
	return formatted
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
