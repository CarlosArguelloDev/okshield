package docker

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func defaultDockerConfigDir() string {
	if dir := os.Getenv("DOCKER_CONFIG"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".docker")
}

// ResolveContext reads Docker CLI context metadata from configDir and returns
// the resolved endpoint host and optional TLS settings. When contextName is
// empty, config.json's currentContext is consulted. The "default" context
// returns empty values so normal socket/env defaults apply.
func ResolveContext(configDir, contextName string) (host string, tlsVerify bool, certPath string, err error) {
	if configDir == "" {
		return "", false, "", nil
	}
	name := strings.TrimSpace(contextName)
	if name == "" {
		data, rerr := os.ReadFile(filepath.Join(configDir, "config.json"))
		if rerr != nil {
			return "", false, "", nil
		}
		var cfg struct {
			CurrentContext string `json:"currentContext"`
		}
		if jerr := json.Unmarshal(data, &cfg); jerr != nil {
			return "", false, "", nil
		}
		name = strings.TrimSpace(cfg.CurrentContext)
	}
	if name == "" || name == "default" {
		return "", false, "", nil
	}

	sum := sha256.Sum256([]byte(name))
	hash := hex.EncodeToString(sum[:])

	metaPath := filepath.Join(configDir, "contexts", "meta", hash, "meta.json")
	data, rerr := os.ReadFile(metaPath)
	if rerr != nil {
		return "", false, "", fmt.Errorf("docker: context %q not found (%s): %w", name, metaPath, rerr)
	}
	var meta struct {
		Endpoints struct {
			Docker struct {
				Host          string `json:"Host"`
				SkipTLSVerify bool   `json:"SkipTLSVerify"`
			} `json:"docker"`
		} `json:"Endpoints"`
	}
	if jerr := json.Unmarshal(data, &meta); jerr != nil {
		return "", false, "", fmt.Errorf("docker: decode context %q metadata: %w", name, jerr)
	}

	host = strings.TrimSpace(meta.Endpoints.Docker.Host)
	tlsDir := filepath.Join(configDir, "contexts", "tls", hash, "docker")
	if _, serr := os.Stat(filepath.Join(tlsDir, "ca.pem")); serr == nil {
		certPath = tlsDir
		tlsVerify = !meta.Endpoints.Docker.SkipTLSVerify
	}
	return host, tlsVerify, certPath, nil
}
