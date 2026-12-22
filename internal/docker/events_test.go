package docker

import (
	"context"
	"io"
	"net/http"
	"runtime"
	"sync"
	"testing"
	"time"
)

type streamRoundTripper struct {
	fn func(r *http.Request) (*http.Response, error)
}

func (s streamRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return s.fn(r)
}

func TestStreamEventsAndCancel(t *testing.T) {
	pr, pw := io.Pipe()
	c, err := NewClient("tcp://fake:2375")
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = streamRoundTripper{func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/events" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       pr,
		}, nil
	}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan Event, 8)
	done := make(chan error, 1)
	go func() {
		done <- c.StreamEvents(ctx, ch)
	}()

	go func() {
		_, _ = pw.Write([]byte(`{"Type":"daemon","Action":"reload","time":1700000000}` + "\n"))
		_, _ = pw.Write([]byte(`{"Type":"container","Action":"start","Actor":{"ID":"c1","Attributes":{"name":"api"}},"time":1700000001}` + "\n"))
		_, _ = pw.Write([]byte(`{"Type":"network","Action":"connect","Actor":{"ID":"n1","Attributes":{"name":"app"}},"timeNano":1700000002000000000}` + "\n"))
	}()

	ev1 := <-ch
	ev2 := <-ch
	if ev1.Type != "container" || ev1.Action != "start" || ev1.ActorID != "c1" || ev1.ActorName != "api" || ev1.Time.Unix() != 1700000001 {
		t.Errorf("unexpected ev1: %+v", ev1)
	}
	if ev2.Type != "network" || ev2.Action != "connect" || ev2.ActorID != "n1" || ev2.ActorName != "app" || ev2.Time.Unix() != 1700000002 {
		t.Errorf("unexpected ev2: %+v", ev2)
	}

	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("StreamEvents did not unblock promptly after cancel")
	}
	_ = pw.Close()
}

func TestStreamsNoGoroutineLeaks(t *testing.T) {
	base := runtime.NumGoroutine()
	c, err := NewClient("tcp://fake:2375")
	if err != nil {
		t.Fatal(err)
	}
	var pipesMu sync.Mutex
	var pipes []*io.PipeWriter
	c.http.Transport = streamRoundTripper{func(r *http.Request) (*http.Response, error) {
		pr, pw := io.Pipe()
		pipesMu.Lock()
		pipes = append(pipes, pw)
		pipesMu.Unlock()
		ct := "application/json"
		if r.URL.Path == "/containers/c1/logs" {
			ct = "application/vnd.docker.multiplexed-stream"
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{ct}},
			Body:       pr,
		}, nil
	}}

	ctx, cancel := context.WithCancel(context.Background())
	evCh := make(chan Event, 1)
	stCh := make(chan Stats, 1)
	lgCh := make(chan LogEntry, 1)
	done := make(chan error, 3)

	go func() { done <- c.StreamEvents(ctx, evCh) }()
	go func() { done <- c.StreamStats(ctx, "c1", stCh) }()
	go func() { done <- c.StreamLogs(ctx, "c1", 10, false, lgCh) }()

	time.Sleep(30 * time.Millisecond)
	cancel()
	for i := 0; i < 3; i++ {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("stream %d did not exit after cancel", i)
		}
	}
	for _, pw := range pipes {
		_ = pw.Close()
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= base {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > base {
		t.Errorf("goroutine leak detected: base=%d after=%d", base, got)
	}
}
