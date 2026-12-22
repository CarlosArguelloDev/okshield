package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// MaxLogLines is the hard upper bound of log lines fetched per container
// request to keep rendered buffers bounded.
const MaxLogLines = 500

const (
	maxLogReadBytes = 512 * 1024
	maxFrameRead    = 256 * 1024
	maxPoolBufCap   = 16 * 1024
)

type muxMode int

const (
	muxAuto muxMode = iota
	muxYes
	muxNo
)

var bufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 4096)
		return &b
	},
}

// SanitizeLine strips ANSI escape sequences (CSI, OSC, DCS/APC/PM/SOS, and
// 2-byte ESC sequences) plus ASCII control characters other than tab, keeping
// UTF-8 intact. Lines with no control bytes return immediately with zero allocs.
func SanitizeLine(s string) string {
	hasCtrl := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			hasCtrl = true
			break
		}
	}
	if !hasCtrl {
		return s
	}

	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); {
		b := s[i]
		if b == 0x1b {
			if i+1 >= len(s) {
				i++
				continue
			}
			next := s[i+1]
			switch next {
			case '[': // CSI: ESC [ params intermediates final(0x40..0x7e)
				i += 2
				for i < len(s) {
					c := s[i]
					i++
					if c >= 0x40 && c <= 0x7e {
						break
					}
				}
			case ']': // OSC: ESC ] ... (BEL or ST)
				i += 2
				for i < len(s) {
					if s[i] == 0x07 {
						i++
						break
					}
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
			case 'P', '_', '^', 'X': // DCS, APC, PM, SOS: terminated by ST (ESC \)
				i += 2
				for i < len(s) {
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
			default: // 2-byte ESC sequence
				i += 2
			}
			continue
		}
		if (b < 0x20 && b != '\t') || b == 0x7f {
			i++
			continue
		}
		out.WriteByte(b)
		i++
	}
	return out.String()
}

func muxModeFromContentType(ct string) muxMode {
	switch {
	case strings.Contains(ct, "multiplexed-stream"):
		return muxYes
	case strings.Contains(ct, "raw-stream"):
		return muxNo
	default:
		return muxAuto
	}
}

// ContainerLogs returns up to `tail` recent log lines (capped at MaxLogLines)
// from a container, demultiplexing Docker's 8-byte stream frames or reading raw
// TTY output based on Content-Type (falling back to header inspection).
func (c *Client) ContainerLogs(ctx context.Context, idOrName string, tail int) ([]string, error) {
	if tail <= 0 || tail > MaxLogLines {
		tail = MaxLogLines
	}
	path := fmt.Sprintf("/containers/%s/logs?stdout=1&stderr=1&tail=%s",
		url.PathEscape(idOrName), strconv.Itoa(tail))
	resp, err := c.doRequestResp(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	mode := muxModeFromContentType(resp.Header.Get("Content-Type"))
	// Cap total read so a pathological single line can never blow RAM.
	limited := io.LimitReader(resp.Body, maxLogReadBytes)
	return demuxLines(limited, tail, mode)
}

func demuxLines(r io.Reader, maxLines int, mode muxMode) ([]string, error) {
	br := bufio.NewReaderSize(r, 8192)
	isMux := mode == muxYes
	if mode == muxAuto {
		peek, err := br.Peek(8)
		if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
			if len(peek) == 0 {
				return nil, nil
			}
		}
		// Docker multiplexed stream frame header: [0|1|2, 0, 0, 0, size_be32]
		isMux = len(peek) == 8 && (peek[0] <= 2) && peek[1] == 0 && peek[2] == 0 && peek[3] == 0
	}

	var plain bytes.Buffer
	if isMux {
		var hdr [8]byte
		bufPtr := bufPool.Get().(*[]byte)
		buf := *bufPtr
		defer func() {
			if cap(buf) <= maxPoolBufCap {
				*bufPtr = buf[:0]
				bufPool.Put(bufPtr)
			}
		}()

		for {
			_, err := io.ReadFull(br, hdr[:])
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			if err != nil {
				return nil, err
			}
			sz := int64(binary.BigEndian.Uint32(hdr[4:8]))
			if sz <= 0 {
				continue
			}
			readSz := min(sz, maxFrameRead)
			if cap(buf) < int(readSz) {
				buf = make([]byte, readSz)
			} else {
				buf = buf[:readSz]
			}
			n, err := io.ReadFull(br, buf)
			plain.Write(buf[:n])
			if err != nil {
				break
			}
			// Discard unread remainder of oversized frames so subsequent 8-byte
			// headers remain aligned.
			if sz > readSz {
				if n > 0 && buf[n-1] != '\n' {
					plain.WriteByte('\n')
				}
				if _, derr := io.CopyN(io.Discard, br, sz-readSz); derr != nil {
					break
				}
			}
		}
	} else {
		_, _ = io.Copy(&plain, br)
	}

	raw := strings.Split(strings.ReplaceAll(plain.String(), "\r\n", "\n"), "\n")
	if maxLines <= 0 {
		maxLines = MaxLogLines
	}
	lines := make([]string, 0, min(len(raw), maxLines))
	for _, line := range raw {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		line = SanitizeLine(line)
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines, nil
}

// LogEntry represents one sanitized log line tagged with its Docker stream ID
// (1 = stdout, 2 = stderr, 0 = unknown).
type LogEntry struct {
	Stream byte
	Line   string
}

// StreamLogs follows a container's logs (follow=1), preserving stdout/stderr
// stream IDs for multiplexed responses and sanitizing ANSI/control sequences.
func (c *Client) StreamLogs(ctx context.Context, idOrName string, tail int, timestamps bool, out chan<- LogEntry) error {
	if tail <= 0 || tail > MaxLogLines {
		tail = MaxLogLines
	}
	path := fmt.Sprintf("/containers/%s/logs?stdout=1&stderr=1&follow=1&tail=%s",
		url.PathEscape(idOrName), strconv.Itoa(tail))
	if timestamps {
		path += "&timestamps=1"
	}
	resp, err := c.doRequestResp(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = resp.Body.Close() })
	defer stop()
	defer resp.Body.Close()

	mode := muxModeFromContentType(resp.Header.Get("Content-Type"))
	br := bufio.NewReaderSize(resp.Body, 8192)
	isMux := mode == muxYes
	if mode == muxAuto {
		peek, err := br.Peek(8)
		if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if len(peek) == 0 {
				return nil
			}
		}
		isMux = len(peek) == 8 && (peek[0] <= 2) && peek[1] == 0 && peek[2] == 0 && peek[3] == 0
	}

	emit := func(stream byte, raw string) error {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			return nil
		}
		line = SanitizeLine(line)
		if line == "" {
			return nil
		}
		select {
		case out <- LogEntry{Stream: stream, Line: line}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	if !isMux {
		scanner := bufio.NewScanner(br)
		scanner.Buffer(make([]byte, 0, 4096), 64*1024)
		for scanner.Scan() {
			if err := emit(1, scanner.Text()); err != nil {
				return err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return scanner.Err()
	}

	var hdr [8]byte
	var buf []byte
	var rem [3]string
	for {
		_, err := io.ReadFull(br, hdr[:])
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				for s := byte(0); s < 3; s++ {
					if rem[s] != "" {
						_ = emit(s, rem[s])
						rem[s] = ""
					}
				}
				return nil
			}
			return fmt.Errorf("docker: log stream %s: %w", idOrName, err)
		}
		stream := hdr[0]
		if stream > 2 {
			stream = 1
		}
		sz := int64(binary.BigEndian.Uint32(hdr[4:8]))
		if sz <= 0 {
			continue
		}
		readSz := min(sz, maxFrameRead)
		if cap(buf) < int(readSz) {
			buf = make([]byte, readSz)
		} else {
			buf = buf[:readSz]
		}
		n, err := io.ReadFull(br, buf)
		if n > 0 {
			chunk := rem[stream] + strings.ReplaceAll(string(buf[:n]), "\r\n", "\n")
			parts := strings.Split(chunk, "\n")
			for i := 0; i < len(parts)-1; i++ {
				if eerr := emit(stream, parts[i]); eerr != nil {
					return eerr
				}
			}
			tailPart := parts[len(parts)-1]
			if len(tailPart) > 16*1024 {
				if eerr := emit(stream, tailPart); eerr != nil {
					return eerr
				}
				tailPart = ""
			}
			rem[stream] = tailPart
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return nil
		}
		if sz > readSz {
			if rem[stream] != "" {
				if eerr := emit(stream, rem[stream]); eerr != nil {
					return eerr
				}
				rem[stream] = ""
			}
			if _, derr := io.CopyN(io.Discard, br, sz-readSz); derr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return nil
			}
		}
	}
}
