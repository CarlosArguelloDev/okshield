package docker

import (
	"context"
	"io"
	"math"
	"net/http"
	"testing"
	"time"
)

const sampleStatsJSON = `{
  "cpu_stats": {
    "cpu_usage": {"total_usage": 200000000, "percpu_usage": [100000000, 100000000]},
    "system_cpu_usage": 1000000000,
    "online_cpus": 4,
    "throttling_data": {"periods": 100, "throttled_periods": 7}
  },
  "precpu_stats": {
    "cpu_usage": {"total_usage": 100000000},
    "system_cpu_usage": 600000000
  },
  "memory_stats": {
    "usage": 52428800,
    "limit": 104857600,
    "stats": {"inactive_file": 2428800}
  },
  "networks": {
    "eth0": {"rx_bytes": 1024, "tx_bytes": 2048},
    "eth1": {"rx_bytes": 512, "tx_bytes": 256}
  },
  "blkio_stats": {
    "io_service_bytes_recursive": [
      {"op": "Read", "value": 4096},
      {"op": "Write", "value": 8192}
    ]
  },
  "pids_stats": {"current": 12}
}`

func TestContainerStats(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/api/stats" || r.URL.Query().Get("stream") != "false" {
			t.Errorf("unexpected stats URL: %s", r.URL)
		}
		w.Write([]byte(sampleStatsJSON))
	}))

	st, err := c.ContainerStats(context.Background(), "api")
	if err != nil {
		t.Fatal(err)
	}
	// cpuDelta = 100e6, sysDelta = 400e6, online_cpus = 4 -> (0.25)*4*100 = 100%
	if math.Abs(st.CPUPercent-100.0) > 0.01 {
		t.Errorf("CPUPercent = %.2f, want 100.0", st.CPUPercent)
	}
	if st.OnlineCPUs != 4 {
		t.Errorf("OnlineCPUs = %d, want 4", st.OnlineCPUs)
	}
	if st.MemUsage != 50000000 {
		t.Errorf("MemUsage = %d, want 50000000", st.MemUsage)
	}
	if st.MemLimit != 104857600 || st.MemPercent <= 47.0 || st.MemPercent >= 48.0 {
		t.Errorf("MemLimit=%d MemPercent=%.2f", st.MemLimit, st.MemPercent)
	}
	if st.NetRxBytes != 1536 || st.NetTxBytes != 2304 {
		t.Errorf("Net rx=%d tx=%d", st.NetRxBytes, st.NetTxBytes)
	}
	if st.BlkReadBytes != 4096 || st.BlkWriteBytes != 8192 {
		t.Errorf("Blk read=%d write=%d", st.BlkReadBytes, st.BlkWriteBytes)
	}
	if st.PIDs != 12 || st.ThrottlePeriods != 100 || st.Throttled != 7 {
		t.Errorf("PIDs=%d Periods=%d Throttled=%d", st.PIDs, st.ThrottlePeriods, st.Throttled)
	}
}

func TestStreamStatsAndCancel(t *testing.T) {
	pr, pw := io.Pipe()
	c, err := NewClient("tcp://fake:2375")
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = streamRoundTripper{func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/containers/api/stats" || r.URL.Query().Get("stream") != "true" {
			t.Errorf("unexpected stream stats URL: %s", r.URL)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       pr,
		}, nil
	}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan Stats, 4)
	done := make(chan error, 1)
	go func() { done <- c.StreamStats(ctx, "api", ch) }()

	go func() {
		_, _ = pw.Write([]byte(sampleStatsJSON + "\n"))
		_, _ = pw.Write([]byte(sampleStatsJSON + "\n"))
	}()

	s1 := <-ch
	s2 := <-ch
	if s1.PIDs != 12 || s2.OnlineCPUs != 4 {
		t.Errorf("unexpected streamed stats: %+v / %+v", s1, s2)
	}

	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("StreamStats did not unblock promptly after cancel")
	}
	_ = pw.Close()
}
