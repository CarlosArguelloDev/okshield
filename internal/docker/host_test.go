package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestParseHost(t *testing.T) {
	tests := []struct {
		in      string
		want    Endpoint
		wantErr bool
	}{
		{"unix:///var/run/docker.sock", Endpoint{Scheme: "unix", Addr: "/var/run/docker.sock"}, false},
		{"tcp://10.0.0.5:2376", Endpoint{Scheme: "tcp", Addr: "10.0.0.5:2376"}, false},
		{"tcp://docker", Endpoint{Scheme: "tcp", Addr: "docker:2375"}, false},
		{"https://docker.example:2376", Endpoint{Scheme: "tcp", Addr: "docker.example:2376", TLS: true}, false},
		{"https://docker.example", Endpoint{Scheme: "tcp", Addr: "docker.example:2376", TLS: true}, false},
		{"ssh://ops@srv.example:2222", Endpoint{Scheme: "ssh", User: "ops", Addr: "srv.example:2222"}, false},
		{"ssh://srv", Endpoint{Scheme: "ssh", Addr: "srv"}, false},
		{"ssh://ops@srv/run/docker.sock", Endpoint{Scheme: "ssh", User: "ops", Addr: "srv", SocketPath: "/run/docker.sock"}, false},
		{"npipe:////./pipe/docker_engine", Endpoint{Scheme: "npipe", Addr: `\\.\pipe\docker_engine`}, false},
		{"unix://", Endpoint{}, true},
		{"ftp://srv", Endpoint{}, true},
		{"/var/run/docker.sock", Endpoint{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseHost(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseHostEmptyUsesDefault(t *testing.T) {
	got, err := ParseHost("")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := ParseHost(DefaultHost())
	if got != want {
		t.Errorf("got %+v, want default %+v", got, want)
	}
}

func TestResolveContext(t *testing.T) {
	dir := t.TempDir()
	name := "prod"
	sum := sha256.Sum256([]byte(name))
	hash := hex.EncodeToString(sum[:])

	metaDir := filepath.Join(dir, "contexts", "meta", hash)
	tlsDir := filepath.Join(dir, "contexts", "tls", hash, "docker")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tlsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"currentContext":"prod"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(metaDir, "meta.json"), []byte(`{"Endpoints":{"docker":{"Host":"tcp://prod.internal:2376","SkipTLSVerify":false}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tlsDir, "ca.pem"), []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}

	host, tlsVerify, certPath, err := ResolveContext(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if host != "tcp://prod.internal:2376" || !tlsVerify || certPath != tlsDir {
		t.Errorf("got host=%q tls=%v cert=%q", host, tlsVerify, certPath)
	}
}

func TestDialSSHCancelledAndCloseIdempotent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := dialSSH(ctx, Endpoint{Scheme: "ssh", Addr: "example.invalid"}); err != context.Canceled {
		t.Fatalf("expected context.Canceled before spawning ssh, got %v", err)
	}
	pr, pw := io.Pipe()
	sc := &stdioConn{r: pr, w: pw}
	if err := sc.Close(); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	if err := sc.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
}
