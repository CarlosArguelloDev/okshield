package docker

import (
	"context"
	"io"
	"net/http"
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
