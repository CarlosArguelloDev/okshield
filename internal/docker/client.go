package docker

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Client talks to the Docker Engine API over unix socket, TCP (optionally mTLS),
// SSH, or named pipe. It is safe for concurrent use.
type Client struct {
	endpoint Endpoint
	http     *http.Client
	base     string
}

// ClientConfig configures how to connect to the Docker Engine API.
type ClientConfig struct {
	Host      string
	Context   string
	CertPath  string
	TLSVerify bool
}

const maxJSONResponseBytes = 16 << 20 // 16 MiB cap against runaway daemon responses

// NewClient builds a client for a DOCKER_HOST-style address ("" = default),
// reading DOCKER_CONTEXT, DOCKER_TLS_VERIFY, and DOCKER_CERT_PATH from the
// environment. No connection is made until the first request.
func NewClient(host string) (*Client, error) {
	tlsVerify := os.Getenv("DOCKER_TLS_VERIFY") != "" && os.Getenv("DOCKER_TLS_VERIFY") != "0"
	return NewClientWithConfig(ClientConfig{
		Host:      host,
		Context:   os.Getenv("DOCKER_CONTEXT"),
		CertPath:  os.Getenv("DOCKER_CERT_PATH"),
		TLSVerify: tlsVerify,
	})
}

// NewClientWithConfig builds a client using explicit endpoint, context, and mTLS settings.
func NewClientWithConfig(cfg ClientConfig) (*Client, error) {
	host := cfg.Host
	tlsVerify := cfg.TLSVerify
	certPath := cfg.CertPath

	if host == "" && cfg.Context != "" {
		ch, cTLS, cCert, err := ResolveContext(defaultDockerConfigDir(), cfg.Context)
		if err != nil {
			return nil, err
		}
		if ch != "" {
			host = ch
			if !tlsVerify {
				tlsVerify = cTLS
			}
			if certPath == "" {
				certPath = cCert
			}
		}
	} else if host == "" {
		if ch, cTLS, cCert, err := ResolveContext(defaultDockerConfigDir(), ""); err == nil && ch != "" {
			host = ch
			if !tlsVerify {
				tlsVerify = cTLS
			}
			if certPath == "" {
				certPath = cCert
			}
		}
	}

	ep, err := ParseHost(host)
	if err != nil {
		return nil, err
	}

	d := net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			switch ep.Scheme {
			case "unix":
				return d.DialContext(ctx, "unix", ep.Addr)
			case "npipe":
				return dialPipe(ctx, ep.Addr)
			case "ssh":
				return dialSSH(ctx, ep)
			default:
				return d.DialContext(ctx, "tcp", ep.Addr)
			}
		},
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     30 * time.Second,
		DisableCompression:  true,
	}

	base := "http://docker"
	if ep.Scheme == "tcp" && (ep.TLS || tlsVerify) {
		ep.TLS = true
		tlsCfg, err := buildTLSConfig(ep.Addr, certPath, tlsVerify)
		if err != nil {
			return nil, err
		}
		tr.TLSClientConfig = tlsCfg
		base = "https://docker"
	}

	return &Client{
		endpoint: ep,
		http:     &http.Client{Transport: tr},
		// Host is ignored for unix/npipe/ssh; unversioned paths use the daemon's
		// current API version (Docker 29 rejects API < 1.44).
		base: base,
	}, nil
}

func buildTLSConfig(addr, certPath string, required bool) (*tls.Config, error) {
	dir := certPath
	if dir == "" {
		dir = defaultDockerConfigDir()
	}
	serverName := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		serverName = h
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: serverName,
	}
	if dir == "" {
		return cfg, nil
	}

	caFile := filepath.Join(dir, "ca.pem")
	if caData, err := os.ReadFile(caFile); err == nil {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caData) {
			return nil, fmt.Errorf("docker: invalid CA certificate in %s", caFile)
		}
		cfg.RootCAs = pool
	} else if required && certPath != "" {
		return nil, fmt.Errorf("docker: read CA certificate %s: %w", caFile, err)
	}

	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")
	if _, cErr := os.Stat(certFile); cErr == nil {
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, fmt.Errorf("docker: load client TLS keypair from %s: %w", dir, err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	} else if required && certPath != "" {
		return nil, fmt.Errorf("docker: missing client certificate %s: %w", certFile, cErr)
	}
	return cfg, nil
}

// Endpoint returns the resolved daemon endpoint.
func (c *Client) Endpoint() Endpoint { return c.endpoint }

// Close releases idle connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// APIError is returned for non-2xx responses.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("docker api: %d %s", e.Status, e.Message)
}

// IsNotFound reports whether err is a 404 from the daemon.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// do performs a GET request and returns the open response body on success.
// The caller must close it.
func (c *Client) do(ctx context.Context, path string) (io.ReadCloser, error) {
	return c.doRequest(ctx, http.MethodGet, path, nil)
}

func (c *Client) doRequestResp(ctx context.Context, method, path string, reqBody io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reqBody)
	if err != nil {
		return nil, err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker: %s: %w", c.endpoint, err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		var body struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
		return nil, &APIError{Status: resp.StatusCode, Message: body.Message}
	}
	return resp, nil
}

func (c *Client) doRequest(ctx context.Context, method, path string, reqBody io.Reader) (io.ReadCloser, error) {
	resp, err := c.doRequestResp(ctx, method, path, reqBody)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

func (c *Client) doNoContent(ctx context.Context, method, path string, reqBody io.Reader) error {
	body, err := c.doRequest(ctx, method, path, reqBody)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, body)
	return body.Close()
}

// getJSON performs a GET request and decodes the JSON body into out.
func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	body, err := c.do(ctx, path)
	if err != nil {
		return err
	}
	defer body.Close()
	if err := json.NewDecoder(io.LimitReader(body, maxJSONResponseBytes)).Decode(out); err != nil {
		return fmt.Errorf("docker: decode %s: %w", path, err)
	}
	return nil
}

// Ping checks daemon reachability.
func (c *Client) Ping(ctx context.Context) error {
	body, err := c.do(ctx, "/_ping")
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 64))
	return body.Close()
}

// Version returns the daemon server version (e.g. "29.0.1").
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"Version"`
	}
	if err := c.getJSON(ctx, "/version", &v); err != nil {
		return "", err
	}
	return v.Version, nil
}
