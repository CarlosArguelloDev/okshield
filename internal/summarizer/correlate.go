package summarizer

import (
	"fmt"
	"sort"
	"time"

	"github.com/CarlosArguelloDev/okshield/internal/docker"
)

// Thresholds for resource anomaly detection.
const (
	HighCPUThreshold = 85.0 // %
	HighMemThreshold = 85.0 // %
)

// AnalyzeOptions configures deterministic pulse correlation.
type AnalyzeOptions struct {
	MaxClusters  int
	CPUThreshold float64
	MemThreshold float64
}

// ContainerInput aggregates the signals of a single container for the
// deterministic correlator.
type ContainerInput struct {
	Detail docker.ContainerDetail
	Stats  docker.Stats
	Logs   []string
}

// ContainerPulse is the synthesized summary for one container.
type ContainerPulse struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Image        string       `json:"image"`
	State        string       `json:"state"`
	Healthy      bool         `json:"healthy"`
	Anomalies    []string     `json:"anomalies,omitempty"`
	TopClusters  []LogCluster `json:"top_clusters,omitempty"`
	ErrorCount   int          `json:"error_count"`
	WarnCount    int          `json:"warn_count"`
	TotalLines   int          `json:"total_lines"`
	CPUPercent   float64      `json:"cpu_percent"`
	MemPercent   float64      `json:"mem_percent"`
	RestartCount int          `json:"restart_count"`
	ExitCode     int          `json:"exit_code"`
	OOMKilled    bool         `json:"oom_killed"`
}

// Report is the executive pulse report returned by /whatsup and -pulse.
type Report struct {
	GeneratedAt time.Time        `json:"generated_at"`
	Total       int              `json:"total"`
	Running     int              `json:"running"`
	Degraded    int              `json:"degraded"`
	Failed      int              `json:"failed"`
	Stopped     int              `json:"stopped"`
	Containers  []ContainerPulse `json:"containers"`
}

// Analyze correlates container states, resource spikes and deduplicated log
// clusters into a compact, deterministic Report using default thresholds.
func Analyze(inputs []ContainerInput, maxClusters int) Report {
	return AnalyzeWithOptions(inputs, AnalyzeOptions{
		MaxClusters:  maxClusters,
		CPUThreshold: HighCPUThreshold,
		MemThreshold: HighMemThreshold,
	})
}

// AnalyzeWithOptions correlates container signals using configurable cluster
// limits and CPU/RAM saturation thresholds.
func AnalyzeWithOptions(inputs []ContainerInput, opts AnalyzeOptions) Report {
	if opts.MaxClusters <= 0 {
		opts.MaxClusters = 5
	}
	if opts.CPUThreshold <= 0 {
		opts.CPUThreshold = HighCPUThreshold
	}
	if opts.MemThreshold <= 0 {
		opts.MemThreshold = HighMemThreshold
	}

	now := time.Now()
	rep := Report{
		GeneratedAt: now,
		Total:       len(inputs),
		Containers:  make([]ContainerPulse, 0, len(inputs)),
	}

	for _, in := range inputs {
		d := in.Detail
		st := in.Stats
		clusters := ClusterLogs(in.Logs)

		errLines, warnLines := 0, 0
		for _, cl := range clusters {
			switch cl.Severity {
			case SevError:
				errLines += cl.Count
			case SevWarn:
				warnLines += cl.Count
			}
		}

		var anomalies []string
		if d.OOMKilled {
			anomalies = append(anomalies, "OOMKilled detected by kernel (out of memory)")
		}
		if !d.Running && d.ExitCode != 0 {
			anomalies = append(anomalies, fmt.Sprintf("Process exited with ExitCode=%d", d.ExitCode))
		}
		if d.Restarting {
			anomalies = append(anomalies, "Container in restart loop (Restarting)")
		}
		if d.RestartCount > 0 && (d.Restarting || !d.Running || d.RestartCount >= 5 || (!d.StartedAt.IsZero() && now.Sub(d.StartedAt) < 24*time.Hour)) {
			anomalies = append(anomalies, fmt.Sprintf("%d accumulated restarts", d.RestartCount))
		}
		if d.Health == "unhealthy" {
			anomalies = append(anomalies, "Healthcheck status UNHEALTHY")
		}

		cpuCap := 100.0
		if d.NanoCPUs > 0 {
			cpuCap = (float64(d.NanoCPUs) / 1e9) * 100.0
		} else if st.OnlineCPUs > 0 {
			cpuCap = float64(st.OnlineCPUs) * 100.0
		}
		normCPU := (st.CPUPercent / cpuCap) * 100.0
		if normCPU >= opts.CPUThreshold {
			if cpuCap > 100.0 || d.NanoCPUs > 0 {
				anomalies = append(anomalies, fmt.Sprintf("CPU spike: %.1f%% (%.0f%% of cap)", st.CPUPercent, normCPU))
			} else {
				anomalies = append(anomalies, fmt.Sprintf("CPU spike: %.1f%%", st.CPUPercent))
			}
		}
		if st.MemPercent >= opts.MemThreshold {
			anomalies = append(anomalies, fmt.Sprintf("RAM pressure: %.1f%%", st.MemPercent))
		}
		if st.Throttled > 0 && (st.ThrottlePeriods == 0 || float64(st.Throttled)/float64(st.ThrottlePeriods) >= 0.05 || st.Throttled >= 100) {
			anomalies = append(anomalies, fmt.Sprintf("CPU throttling active (%d periods)", st.Throttled))
		}

		top := clusters
		if len(top) > opts.MaxClusters {
			top = top[:opts.MaxClusters]
		}

		failed := !d.Running && (d.ExitCode != 0 || d.OOMKilled || d.Dead)
		cleanlyStopped := !d.Running && !failed
		degraded := !failed && !cleanlyStopped && (len(anomalies) > 0 || errLines > 0)

		switch {
		case failed:
			rep.Failed++
		case degraded:
			rep.Degraded++
		case cleanlyStopped:
			rep.Stopped++
		default:
			if d.Running {
				rep.Running++
			}
		}

		rep.Containers = append(rep.Containers, ContainerPulse{
			ID:           d.ID,
			Name:         d.Name,
			Image:        d.Image,
			State:        d.State,
			Healthy:      !failed && !degraded,
			Anomalies:    anomalies,
			TopClusters:  top,
			ErrorCount:   errLines,
			WarnCount:    warnLines,
			TotalLines:   len(in.Logs),
			CPUPercent:   st.CPUPercent,
			MemPercent:   st.MemPercent,
			RestartCount: d.RestartCount,
			ExitCode:     d.ExitCode,
			OOMKilled:    d.OOMKilled,
		})
	}

	// Sort unhealthy/anomalous containers first so the operator sees issues at the top.
	sort.Slice(rep.Containers, func(a, b int) bool {
		ca, cb := rep.Containers[a], rep.Containers[b]
		if ca.Healthy != cb.Healthy {
			return !ca.Healthy
		}
		if len(ca.Anomalies) != len(cb.Anomalies) {
			return len(ca.Anomalies) > len(cb.Anomalies)
		}
		if ca.ErrorCount != cb.ErrorCount {
			return ca.ErrorCount > cb.ErrorCount
		}
		return ca.Name < cb.Name
	})

	return rep
}
