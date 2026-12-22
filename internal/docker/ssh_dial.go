package docker

import (
	"context"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// dialSSH connects to a remote Docker Engine over ssh:// using `ssh ... docker system dial-stdio`.
// Process lifetime is owned by the returned net.Conn (not ctx) so http.Transport
// can safely pool and reuse the connection across requests.
func dialSSH(ctx context.Context, ep Endpoint) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := exec.LookPath("ssh"); err != nil {
		return nil, fmt.Errorf("docker: ssh client not found in PATH: %w", err)
	}
	host, port, err := net.SplitHostPort(ep.Addr)
	if err != nil {
		host = ep.Addr
		port = ""
	}
	target := host
	if ep.User != "" {
		target = ep.User + "@" + host
	}

	args := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=5"}
	if port != "" {
		args = append(args, "-p", port)
	}
	remoteCmd := "docker system dial-stdio"
	if ep.SocketPath != "" {
		remoteCmd = "docker -H " + shellQuote("unix://"+ep.SocketPath) + " system dial-stdio"
	}
	args = append(args, "--", target, remoteCmd)

	cmd := exec.Command("ssh", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("docker: ssh stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("docker: ssh stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("docker: start ssh %s: %w", target, err)
	}
	if err := ctx.Err(); err != nil {
		conn := &stdioConn{r: stdout, w: stdin, cmd: cmd}
		_ = conn.Close()
		return nil, err
	}
	return &stdioConn{
		r:   stdout,
		w:   stdin,
		cmd: cmd,
	}, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

type stdioConn struct {
	r         io.ReadCloser
	w         io.WriteCloser
	cmd       *exec.Cmd
	closeOnce sync.Once
	closeErr  error
}

func (c *stdioConn) Read(p []byte) (int, error)  { return c.r.Read(p) }
func (c *stdioConn) Write(p []byte) (int, error) { return c.w.Write(p) }

func (c *stdioConn) Close() error {
	c.closeOnce.Do(func() {
		if c.w != nil {
			_ = c.w.Close()
		}
		if c.r != nil {
			_ = c.r.Close()
		}
		if c.cmd != nil {
			if c.cmd.Process != nil {
				_ = c.cmd.Process.Kill()
			}
			c.closeErr = c.cmd.Wait()
		}
	})
	return c.closeErr
}

func (c *stdioConn) LocalAddr() net.Addr              { return stdioAddr("local") }
func (c *stdioConn) RemoteAddr() net.Addr             { return stdioAddr("ssh") }
func (c *stdioConn) SetDeadline(time.Time) error      { return nil }
func (c *stdioConn) SetReadDeadline(time.Time) error  { return nil }
func (c *stdioConn) SetWriteDeadline(time.Time) error { return nil }

type stdioAddr string

func (a stdioAddr) Network() string { return string(a) }
func (a stdioAddr) String() string  { return string(a) }
