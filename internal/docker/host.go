// Package docker is a fast, minimal pure-Go client for the Docker Engine API.
// It deliberately avoids the full moby SDK to keep startup fast, the binary
// small, and resident memory low.
package docker

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Endpoint describes how to reach the Docker daemon.
type Endpoint struct {
	Scheme     string // "unix", "tcp", "ssh" or "npipe"
	Addr       string // socket path, host:port or pipe path
	TLS        bool   // true for https:// endpoints
	User       string // optional SSH username
	SocketPath string // optional remote socket path for ssh://
}

func (e Endpoint) String() string {
	switch e.Scheme {
	case "tcp":
		if e.TLS {
			return "https://" + e.Addr
		}
		return "tcp://" + e.Addr
	case "ssh":
		prefix := "ssh://"
		if e.User != "" {
			prefix += e.User + "@"
		}
		return prefix + e.Addr + e.SocketPath
	default:
		return e.Scheme + "://" + e.Addr
	}
}

// DefaultHost returns the platform default daemon address by probing active
// contexts and well-known Docker/Podman sockets on Unix.
func DefaultHost() string {
	if runtime.GOOS == "windows" {
		return "npipe:////./pipe/docker_engine"
	}
	return ResolveDefaultHost()
}

// ResolveDefaultHost probes active Docker context and common Unix sockets
// (rootless Docker, Docker Desktop, OrbStack, Colima, system Docker, Podman).
func ResolveDefaultHost() string {
	if h, _, _, err := ResolveContext(defaultDockerConfigDir(), os.Getenv("DOCKER_CONTEXT")); err == nil && h != "" {
		return h
	}
	for _, sock := range candidateUnixSockets() {
		if sock == "" {
			continue
		}
		if fi, err := os.Stat(sock); err == nil && fi.Mode()&os.ModeSocket != 0 {
			return "unix://" + sock
		}
	}
	return "unix:///var/run/docker.sock"
}

func candidateUnixSockets() []string {
	var out []string
	xdg := os.Getenv("XDG_RUNTIME_DIR")
	home, _ := os.UserHomeDir()
	if xdg != "" {
		out = append(out, filepath.Join(xdg, "docker.sock"))
	}
	if home != "" {
		out = append(out,
			filepath.Join(home, ".docker", "run", "docker.sock"),
			filepath.Join(home, ".orbstack", "run", "docker.sock"),
			filepath.Join(home, ".colima", "default", "docker.sock"),
		)
	}
	out = append(out, "/var/run/docker.sock")
	if xdg != "" {
		out = append(out, filepath.Join(xdg, "podman", "podman.sock"))
	}
	out = append(out, "/run/podman/podman.sock")
	return out
}

// ParseHost parses a DOCKER_HOST-style value. An empty string resolves to
// DefaultHost(). Supports unix://, npipe://, tcp://, http://, https://, and ssh://.
func ParseHost(host string) (Endpoint, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		host = DefaultHost()
	}
	scheme, rest, ok := strings.Cut(host, "://")
	if !ok {
		return Endpoint{}, fmt.Errorf("docker: invalid host %q: missing scheme", host)
	}
	switch scheme {
	case "unix":
		if rest == "" {
			return Endpoint{}, fmt.Errorf("docker: invalid host %q: empty socket path", host)
		}
		return Endpoint{Scheme: "unix", Addr: rest}, nil
	case "npipe":
		// npipe:////./pipe/docker_engine -> \\.\pipe\docker_engine
		p := strings.ReplaceAll(strings.TrimPrefix(rest, "//"), "/", `\`)
		if !strings.HasPrefix(p, `\\`) {
			p = `\\` + strings.TrimLeft(p, `\`)
		}
		return Endpoint{Scheme: "npipe", Addr: p}, nil
	case "tcp", "http":
		u, err := url.Parse("tcp://" + rest)
		if err != nil || u.Host == "" {
			return Endpoint{}, fmt.Errorf("docker: invalid host %q", host)
		}
		addr := u.Host
		if u.Port() == "" {
			addr += ":2375"
		}
		return Endpoint{Scheme: "tcp", Addr: addr}, nil
	case "https":
		u, err := url.Parse("https://" + rest)
		if err != nil || u.Host == "" {
			return Endpoint{}, fmt.Errorf("docker: invalid host %q", host)
		}
		addr := u.Host
		if u.Port() == "" {
			addr += ":2376"
		}
		return Endpoint{Scheme: "tcp", Addr: addr, TLS: true}, nil
	case "ssh":
		u, err := url.Parse("ssh://" + rest)
		if err != nil || u.Host == "" {
			return Endpoint{}, fmt.Errorf("docker: invalid host %q", host)
		}
		user := ""
		if u.User != nil {
			user = u.User.Username()
		}
		return Endpoint{
			Scheme:     "ssh",
			User:       user,
			Addr:       u.Host,
			SocketPath: u.Path,
		}, nil
	default:
		return Endpoint{}, fmt.Errorf("docker: unsupported scheme %q", scheme)
	}
}
