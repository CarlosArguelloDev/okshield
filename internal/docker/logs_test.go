package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func muxFrame(stream byte, payload string) []byte {
	var b bytes.Buffer
	var hdr [8]byte
	hdr[0] = stream
	binary.BigEndian.PutUint32(hdr[4:8], uint32(len(payload)))
	b.Write(hdr[:])
	b.WriteString(payload)
	return b.Bytes()
}

func TestContainerLogsMultiplexed(t *testing.T) {
	var stream bytes.Buffer
	stream.Write(muxFrame(1, "2026-10-22 INFO starting server on :8080\n"))
	stream.Write(muxFrame(2, "2026-10-22 ERROR connection refused to 10.0.0.5:5432\n"))

	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/api/logs" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
		w.Write(stream.Bytes())
	}))

	got, err := c.ContainerLogs(context.Background(), "api", 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"2026-10-22 INFO starting server on :8080",
		"2026-10-22 ERROR connection refused to 10.0.0.5:5432",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestContainerLogsRawTTYAndTailCap(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
		w.Write([]byte("line1\nline2\nline3\n"))
	}))
	got, err := c.ContainerLogs(context.Background(), "tty", 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"line2", "line3"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDemuxLinesOversizedFrameStaysAligned(t *testing.T) {
	big := strings.Repeat("A", 300*1024) + "\n"
	var stream bytes.Buffer
	stream.Write(muxFrame(1, big))
	stream.Write(muxFrame(2, "second-frame-ok\n"))

	got, err := demuxLines(&stream, 10, muxYes)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (%v)", len(got), got)
	}
	if !strings.HasSuffix(got[1], "second-frame-ok") {
		t.Errorf("second frame corrupted: %q", got[1])
	}
}

func TestSanitizeLineAndContentType(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "INFO ready\tport=8080", "INFO ready\tport=8080"},
		{"utf8", "café ✓ ok", "café ✓ ok"},
		{"csi_color_clear", "\x1b[31mERR\x1b[0m \x1b[2Jboom", "ERR boom"},
		{"osc_bel", "\x1b]52;c;aGVsbG8=\x07after", "after"},
		{"osc_st", "\x1b]0;title\x1b\\msg", "msg"},
		{"ctrl_chars", "a\x00b\x07c\x7fd", "abcd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SanitizeLine(tt.in); got != tt.want {
				t.Errorf("SanitizeLine(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	if got := muxModeFromContentType("application/vnd.docker.raw-stream"); got != muxNo {
		t.Errorf("raw-stream mode = %v", got)
	}
	if got := muxModeFromContentType("application/vnd.docker.multiplexed-stream"); got != muxYes {
		t.Errorf("multiplexed-stream mode = %v", got)
	}
	if got := muxModeFromContentType("application/octet-stream"); got != muxAuto {
		t.Errorf("auto mode = %v", got)
	}

	// Ensure a raw TTY payload that starts with [1,0,0,0,...] is NOT misread as mux when Content-Type says raw.
	raw := []byte{1, 0, 0, 0, 0, 0, 0, 5}
	raw = append(raw, []byte("hello\n")...)
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
		w.Write(raw)
	}))
	got, err := c.ContainerLogs(context.Background(), "raw", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "hello" {
		t.Errorf("raw-stream with mux-like prefix got %q, want [hello]", got)
	}
}

func TestStreamLogsMuxAndRawCancel(t *testing.T) {
	// 1. Multiplexed stream preserving stdout/stderr, ANSI stripping, and partial line assembly.
	pr, pw := io.Pipe()
	c, err := NewClient("tcp://fake:2375")
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = streamRoundTripper{func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("follow") != "1" || r.URL.Query().Get("timestamps") != "1" {
			t.Errorf("unexpected stream logs query: %s", r.URL.RawQuery)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/vnd.docker.multiplexed-stream"}},
			Body:       pr,
		}, nil
	}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan LogEntry, 8)
	done := make(chan error, 1)
	go func() { done <- c.StreamLogs(ctx, "api", 50, true, ch) }()

	go func() {
		_, _ = pw.Write(muxFrame(1, "hel"))
		_, _ = pw.Write(muxFrame(1, "lo\n"))
		_, _ = pw.Write(muxFrame(2, "\x1b[31mboom\x1b[0m\n"))
	}()

	e1 := <-ch
	e2 := <-ch
	if e1.Stream != 1 || e1.Line != "hello" {
		t.Errorf("e1 = %+v, want stdout hello", e1)
	}
	if e2.Stream != 2 || e2.Line != "boom" {
		t.Errorf("e2 = %+v, want stderr boom", e2)
	}

	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("StreamLogs mux did not unblock promptly after cancel")
	}
	_ = pw.Close()

	// 2. Raw TTY stream with cancellation.
	pr2, pw2 := io.Pipe()
	c.http.Transport = streamRoundTripper{func(_ *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/vnd.docker.raw-stream"}},
			Body:       pr2,
		}, nil
	}}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	ch2 := make(chan LogEntry, 4)
	done2 := make(chan error, 1)
	go func() { done2 <- c.StreamLogs(ctx2, "tty", 10, false, ch2) }()
	go func() { _, _ = pw2.Write([]byte("\x1b[32mraw-ok\x1b[0m\n")) }()

	re := <-ch2
	if re.Stream != 1 || re.Line != "raw-ok" {
		t.Errorf("raw entry = %+v", re)
	}
	cancel2()
	select {
	case err := <-done2:
		if err != context.Canceled {
			t.Fatalf("expected context.Canceled on raw stream, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("StreamLogs raw did not unblock promptly after cancel")
	}
	_ = pw2.Close()
}

func FuzzDemuxLines(f *testing.F) {
	f.Add(muxFrame(1, "hello\nworld\n"), 10)
	f.Add([]byte("raw tty\n\x1b[31mred\x1b[0m\n"), 5)
	f.Add([]byte{1, 0, 0, 0, 0, 0, 0, 2, 'a', '\n'}, 0)
	f.Add([]byte{2, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 'x'}, 20)
	f.Fuzz(func(t *testing.T, data []byte, maxLines int) {
		if maxLines > 1000 {
			maxLines = 1000
		}
		lines, err := demuxLines(bytes.NewReader(data), maxLines, muxAuto)
		if err != nil {
			return
		}
		if maxLines > 0 && len(lines) > maxLines {
			t.Fatalf("demuxLines returned %d lines > maxLines %d", len(lines), maxLines)
		}
	})
}

func BenchmarkDemuxLines(b *testing.B) {
	var stream bytes.Buffer
	for i := 0; i < 200; i++ {
		stream.Write(muxFrame(1, "2026-10-22T09:15:02Z INFO handling request ok\n"))
	}
	data := stream.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = demuxLines(bytes.NewReader(data), MaxLogLines, muxYes)
	}
}
