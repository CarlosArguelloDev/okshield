package summarizer

import (
	"testing"
	"time"

	"github.com/CarlosArguelloDev/okshield/internal/docker"
)

func TestAnalyzeCorrelatesStateStatsAndLogs(t *testing.T) {
	inputs := []ContainerInput{
		{
			Detail: docker.ContainerDetail{
				Container: docker.Container{ID: "id1", Name: "healthy-web", Image: "nginx:alpine", State: "running"},
				Running:   true,
			},
			Stats: docker.Stats{CPUPercent: 3.5, MemPercent: 12.0},
			Logs:  []string{"2026-10-22T09:00:00Z INFO GET /health 200"},
		},
		{
			Detail: docker.ContainerDetail{
				Container:    docker.Container{ID: "id2", Name: "oom-worker", Image: "worker:1", State: "exited"},
				Running:      false,
				OOMKilled:    true,
				ExitCode:     137,
				RestartCount: 3,
			},
			Stats: docker.Stats{MemPercent: 98.4},
			Logs: []string{
				"2026-10-22T09:01:00Z ERROR out of memory allocating 67108864 bytes",
				"2026-10-22T09:01:01Z ERROR out of memory allocating 134217728 bytes",
			},
		},
	}

	rep := Analyze(inputs, 5)
	if rep.Total != 2 || rep.Running != 1 || rep.Failed != 1 {
		t.Fatalf("counts: total=%d running=%d failed=%d", rep.Total, rep.Running, rep.Failed)
	}
	top := rep.Containers[0]
	if top.Name != "oom-worker" || top.ID != "id2" || top.Healthy {
		t.Fatalf("expected oom-worker first and unhealthy, got %+v", top)
	}
	if len(top.Anomalies) < 3 {
		t.Errorf("expected >=3 anomalies (OOM, ExitCode, Restarts), got %v", top.Anomalies)
	}
	if len(top.TopClusters) != 1 || top.TopClusters[0].Count != 2 {
		t.Errorf("expected 2 OOM lines clustered into 1 template, got %+v", top.TopClusters)
	}
}

func TestAnalyzeStoppedCleanAndScalingAndStaleCounters(t *testing.T) {
	oldStart := time.Now().Add(-14 * 24 * time.Hour)
	inputs := []ContainerInput{
		{
			Detail: docker.ContainerDetail{
				Container: docker.Container{Name: "migration-job", State: "exited"},
				Running:   false,
				ExitCode:  0,
			},
			Logs: []string{"2026-10-22T09:00:00Z INFO migrations completed"},
		},
		{
			Detail: docker.ContainerDetail{
				Container:    docker.Container{Name: "stable-multicore", State: "running"},
				Running:      true,
				RestartCount: 1, // stale single restart 14d ago
				StartedAt:    oldStart,
			},
			Stats: docker.Stats{
				CPUPercent:      120.0, // 30% of 4 cores
				OnlineCPUs:      4,
				ThrottlePeriods: 1000,
				Throttled:       2, // 0.2% throttling -> ignore
			},
		},
		{
			Detail: docker.ContainerDetail{
				Container: docker.Container{Name: "capped-hot", State: "running"},
				Running:   true,
				NanoCPUs:  5e8, // 0.5 CPU = 50% cap
			},
			Stats: docker.Stats{
				CPUPercent:      48.0, // 96% of 50% cap
				ThrottlePeriods: 100,
				Throttled:       20, // 20% throttled
			},
		},
	}

	rep := AnalyzeWithOptions(inputs, AnalyzeOptions{MaxClusters: 5, CPUThreshold: 85, MemThreshold: 85})
	if rep.Stopped != 1 || rep.Failed != 0 || rep.Running != 1 || rep.Degraded != 1 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if rep.Containers[0].Name != "capped-hot" || len(rep.Containers[0].Anomalies) != 2 {
		t.Errorf("expected capped-hot degraded with CPU spike + throttling, got %+v", rep.Containers[0])
	}
	for _, cp := range rep.Containers {
		if cp.Name == "migration-job" && !cp.Healthy {
			t.Errorf("cleanly exited migration-job should be healthy/stopped: %+v", cp)
		}
		if cp.Name == "stable-multicore" && !cp.Healthy {
			t.Errorf("stable-multicore should not trigger false positives: %+v", cp)
		}
	}
}
