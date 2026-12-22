package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"reflect"
	"strings"
	"testing"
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
