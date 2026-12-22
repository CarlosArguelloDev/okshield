package tui

import (
	"fmt"
	"strings"

	zone "github.com/lrstanley/bubblezone"

	"github.com/CarlosArguelloDev/okshield/internal/summarizer"
)

func (m Model) renderPulse(maxLines int) string {
	s := m.styles
	tr := m.tr()
	if !m.hasPulse {
		return s.Muted.Render(tr.PulseHint)
	}
	rep := m.pulse
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s %d   %s %d   %s %d\n\n",
		s.Title.Render(tr.PulseTitle),
		s.StatusBadge(HealthOK, GlyphRunning), rep.Running,
		s.StatusBadge(HealthDegraded, GlyphDegraded), rep.Degraded,
		s.StatusBadge(HealthError, GlyphDown), rep.Failed,
	)

	if len(rep.Containers) == 0 {
		b.WriteString(s.Muted.Render(tr.PulseNoContainers))
		return b.String()
	}

	containers := rep.Containers
	if sel, ok := m.selectedContainer(); ok {
		filtered := make([]summarizer.ContainerPulse, 0, 1)
		for _, cp := range rep.Containers {
			if (cp.ID != "" && cp.ID == sel.ID) || cp.Name == sel.Name {
				filtered = append(filtered, cp)
				break
			}
		}
		containers = filtered
	}

	clusterIdx := 0
	for idx, cp := range containers {
		if idx > 0 {
			b.WriteByte('\n')
		}
		badge := s.StatusBadge(HealthOK, GlyphRunning)
		if !cp.Healthy {
			if cp.OOMKilled {
				badge = s.StatusBadge(HealthError, GlyphError)
			} else if cp.State == "exited" || cp.ExitCode != 0 {
				badge = s.StatusBadge(HealthError, GlyphDown)
			} else {
				badge = s.StatusBadge(HealthDegraded, GlyphDegraded)
			}
		}
		fmt.Fprintf(&b, "%s  %s  %s\n",
			badge,
			s.Selected.Render(fmt.Sprintf("%-16s", cp.Name)),
			s.Muted.Render(fmt.Sprintf("CPU %4.1f%% · RAM %4.1f%% · logs %-3d (err:%d warn:%d)",
				cp.CPUPercent, cp.MemPercent, cp.TotalLines, cp.ErrorCount, cp.WarnCount)),
		)

		for _, a := range cp.Anomalies {
			b.WriteString("   " + s.StatusBadge(HealthDegraded, GlyphDegraded) + " " + s.Warn.Render(a) + "\n")
		}
		for _, cl := range cp.TopClusters {
			if cl.Severity == summarizer.SevInfo && len(cp.Anomalies) == 0 && cp.ErrorCount > 0 {
				continue
			}
			b.WriteString("   " + m.formatCluster(clusterIdx, cl) + "\n")
			clusterIdx++
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m Model) filteredClusters() []summarizer.LogCluster {
	if m.filterQuery == "" && m.logLevel == "" {
		return m.clusters
	}
	q := strings.ToLower(m.filterQuery)
	out := make([]summarizer.LogCluster, 0, len(m.clusters))
	for _, cl := range m.clusters {
		if m.logLevel != "" && cl.Severity != m.logLevel {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(cl.Template), q) && !strings.Contains(strings.ToLower(cl.Sample), q) {
			continue
		}
		out = append(out, cl)
	}
	return out
}

func (m Model) filteredLogs() []string {
	if m.filterQuery == "" && m.logLevel == "" {
		return m.logs
	}
	q := strings.ToLower(m.filterQuery)
	out := make([]string, 0, len(m.logs))
	for _, line := range m.logs {
		if q != "" && !strings.Contains(strings.ToLower(line), q) {
			continue
		}
		if m.logLevel != "" {
			sev, _ := summarizer.NormalizeLine(line)
			if sev != m.logLevel {
				continue
			}
		}
		out = append(out, line)
	}
	return out
}

func (m Model) renderLogs(maxLines int) string {
	s := m.styles
	tr := m.tr()
	var b strings.Builder

	c, ok := m.selectedContainer()
	if !ok {
		b.WriteString(s.Muted.Render(tr.LogsSelectHint))
		return b.String()
	}

	dedupBtn := s.Key.Render("[ " + IconCopy + " Copy Deduplicated ]")
	if m.flashBtn == "copy-logs-dedup" {
		dedupBtn = s.StatusBadge(HealthOK, " "+IconCheck+" Copied Deduplicated ")
	}
	rawBtn := s.Key.Render("[ " + IconCopy + " Copy All Logs ]")
	if m.flashBtn == "copy-logs-raw" {
		rawBtn = s.StatusBadge(HealthOK, " "+IconCheck+" Copied All Logs ")
	}
	var pills strings.Builder
	if m.logFollow {
		pills.WriteString(" " + s.StatusBadge(HealthOK, " FOLLOW "))
	}
	if m.logTimestamps {
		pills.WriteString(" " + s.StatusBadge(HealthInfo, " TS "))
	}
	if m.logLevel != "" {
		h := HealthInfo
		switch m.logLevel {
		case summarizer.SevError:
			h = HealthError
		case summarizer.SevWarn:
			h = HealthDegraded
		}
		pills.WriteString(" " + s.StatusBadge(h, " "+m.logLevel+" "))
	}
	clusters := m.filteredClusters()
	rawLogs := m.filteredLogs()

	fmt.Fprintf(&b, "%s %s %s%s  %s\n",
		s.Title.Render(tr.LogsTitle),
		s.Text.Render(c.Name),
		s.Muted.Render(fmt.Sprintf(tr.LogsRingCount, len(rawLogs), len(clusters))),
		pills.String(),
		zone.Mark("copy-logs-dedup", dedupBtn),
	)
	b.WriteString(s.Muted.Render("  F follow · t timestamps · e level · f filter") + "\n")

	if len(m.logs) == 0 {
		if m.detail.ID == c.ID && (m.detail.LogDriver == "none" || m.detail.LogDriver == "awslogs" || m.detail.LogDriver == "gcplogs") {
			b.WriteString(s.Warn.Render(fmt.Sprintf("Logging driver %q does not support reading logs locally via Docker Engine API.", m.detail.LogDriver)))
			return b.String()
		}
		if m.logFollow {
			b.WriteString(s.Muted.Render("Waiting for log output…"))
			return b.String()
		}
		b.WriteString(s.Muted.Render(tr.LogsEmpty))
		return b.String()
	}

	if len(clusters) == 0 {
		b.WriteString(s.Muted.Render("No log entries match the active filter/level."))
		return b.String()
	}

	for i := 0; i < len(clusters); i++ {
		b.WriteString("  " + m.formatCluster(i, clusters[i]) + "\n")
	}

	b.WriteString("\n" + s.Title.Render(tr.LogsRecent) + "  " + zone.Mark("copy-logs-raw", rawBtn) + "\n")
	for _, line := range rawLogs {
		b.WriteString("  " + s.Muted.Render(line) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m Model) formatCluster(idx int, cl summarizer.LogCluster) string {
	s := m.styles
	var badge string
	var count string
	switch cl.Severity {
	case summarizer.SevError:
		badge = s.StatusBadge(HealthError, GlyphError)
		count = s.Err.Render(fmt.Sprintf("x%d:", cl.Count))
	case summarizer.SevWarn:
		badge = s.StatusBadge(HealthDegraded, GlyphDegraded)
		count = s.Warn.Render(fmt.Sprintf("x%d:", cl.Count))
	default:
		badge = s.StatusBadge(HealthInfo, GlyphInfo)
		count = s.OK.Render(fmt.Sprintf("x%d:", cl.Count))
	}
	return zone.Mark(fmt.Sprintf("cluster-%d", idx), badge) + " " + count + " " + s.Text.Render(cl.Template)
}

func (m Model) visibleClusters() []summarizer.LogCluster {
	if m.tab == TabLogs {
		return m.filteredClusters()
	}
	if !m.hasPulse {
		return nil
	}
	containers := m.pulse.Containers
	if sel, ok := m.selectedContainer(); ok {
		var matched []summarizer.ContainerPulse
		for _, cp := range m.pulse.Containers {
			if (cp.ID != "" && cp.ID == sel.ID) || cp.Name == sel.Name {
				matched = []summarizer.ContainerPulse{cp}
				break
			}
		}
		containers = matched
	}
	var out []summarizer.LogCluster
	for _, cp := range containers {
		for _, cl := range cp.TopClusters {
			if cl.Severity == summarizer.SevInfo && len(cp.Anomalies) == 0 && cp.ErrorCount > 0 {
				continue
			}
			out = append(out, cl)
		}
	}
	return out
}
