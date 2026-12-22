package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/CarlosArguelloDev/okshield/internal/docker"
	"github.com/CarlosArguelloDev/okshield/internal/summarizer"
)

type fakePulseClient struct {
	containers []docker.Container
	details    map[string]docker.ContainerDetail
	stats      map[string]docker.Stats
	logs       map[string][]string
	delay      time.Duration
}

func (f fakePulseClient) ListContainers(context.Context) ([]docker.Container, error) {
	return f.containers, nil
}
func (f fakePulseClient) InspectContainer(_ context.Context, id string) (docker.ContainerDetail, error) {
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	return f.details[id], nil
}
func (f fakePulseClient) ContainerStats(_ context.Context, id string) (docker.Stats, error) {
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	return f.stats[id], nil
}
func (f fakePulseClient) ContainerLogs(_ context.Context, id string, _ int) ([]string, error) {
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	return f.logs[id], nil
}

func TestRunOneShotExitCodesAndFormats(t *testing.T) {
	fc := fakePulseClient{
		containers: []docker.Container{
			{ID: "ok", Name: "web", State: "running"},
			{ID: "stop", Name: "migrate", State: "exited"},
		},
		details: map[string]docker.ContainerDetail{
			"ok":   {Container: docker.Container{ID: "ok", Name: "web", State: "running"}, Running: true},
			"stop": {Container: docker.Container{ID: "stop", Name: "migrate", State: "exited"}, Running: false, ExitCode: 0},
		},
		logs: map[string][]string{
			"ok":   {"2026-10-22T09:00:00Z INFO ready"},
			"stop": {"2026-10-22T09:00:00Z INFO done"},
		},
	}

	var buf bytes.Buffer
	code, err := runOneShot(context.Background(), fc, &buf, pulseOptions{format: "text", timeout: 5 * time.Second})
	if err != nil || code != 0 {
		t.Fatalf("healthy+stopped expected exit 0, got code=%d err=%v", code, err)
	}
	if !strings.Contains(buf.String(), "1 running, 0 degraded, 0 failed, 1 stopped") {
		t.Errorf("unexpected text summary:\n%s", buf.String())
	}

	// Degraded container -> exit code 1.
	fc.logs["ok"] = []string{"2026-10-22T09:00:00Z ERROR boom"}
	buf.Reset()
	code, err = runOneShot(context.Background(), fc, &buf, pulseOptions{format: "json", unhealthyOnly: true, timeout: 5 * time.Second})
	if err != nil || code != 1 {
		t.Fatalf("degraded expected exit 1, got code=%d err=%v", code, err)
	}
	var rep summarizer.Report
	if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, buf.String())
	}
	if rep.Degraded != 1 || len(rep.Containers) != 1 || rep.Containers[0].Name != "web" {
		t.Errorf("unexpected json report with unhealthyOnly: %+v", rep)
	}

	// Failed container -> exit code 2; filter excludes it -> exit code 0.
	fc.containers = append(fc.containers, docker.Container{ID: "bad", Name: "crash", State: "exited"})
	fc.details["bad"] = docker.ContainerDetail{Container: docker.Container{ID: "bad", Name: "crash", State: "exited"}, ExitCode: 137, OOMKilled: true}
	buf.Reset()
	code, err = runOneShot(context.Background(), fc, &buf, pulseOptions{format: "text", timeout: 5 * time.Second})
	if err != nil || code != 2 {
		t.Fatalf("failed expected exit 2, got code=%d err=%v", code, err)
	}
	buf.Reset()
	code, err = runOneShot(context.Background(), fc, &buf, pulseOptions{format: "text", container: "migrate", timeout: 5 * time.Second})
	if err != nil || code != 0 {
		t.Fatalf("filtered clean stopped expected exit 0, got code=%d err=%v", code, err)
	}
}

func TestRunOneShotConcurrentSpeedup(t *testing.T) {
	containers := make([]docker.Container, 16)
	details := make(map[string]docker.ContainerDetail, 16)
	for i := range containers {
		id := string(rune('a' + i))
		containers[i] = docker.Container{ID: id, Name: "svc-" + id, State: "running"}
		details[id] = docker.ContainerDetail{Container: containers[i], Running: true}
	}
	fc := fakePulseClient{containers: containers, details: details, delay: 25 * time.Millisecond}
	var buf bytes.Buffer
	start := time.Now()
	code, err := runOneShot(context.Background(), fc, &buf, pulseOptions{format: "text", timeout: 5 * time.Second})
	elapsed := time.Since(start)
	if err != nil || code != 0 {
		t.Fatalf("concurrent runOneShot failed: code=%d err=%v", code, err)
	}
	if elapsed > 300*time.Millisecond {
		t.Errorf("runOneShot took %v, expected < 300ms with 8-worker pool", elapsed)
	}
}
