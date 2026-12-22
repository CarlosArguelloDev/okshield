package docker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const maxTopRows = 32

// SystemDF summarizes Docker daemon disk usage from /system/df.
type SystemDF struct {
	LayersSize        int64
	ImagesCount       int
	ImagesSize        int64
	ReclaimableImages int64
	ContainersCount   int
	ContainersSize    int64
	VolumesCount      int
	VolumesSize       int64
	BuildCacheSize    int64
}

// StartContainer starts a stopped or created container.
func (c *Client) StartContainer(ctx context.Context, id string) error {
	return c.doNoContent(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/start", nil)
}

// StopContainer gracefully stops a running or paused container.
func (c *Client) StopContainer(ctx context.Context, id string) error {
	return c.doNoContent(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/stop", nil)
}

// KillContainer sends SIGKILL to a running container.
func (c *Client) KillContainer(ctx context.Context, id string) error {
	return c.doNoContent(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/kill", nil)
}

// RestartContainer restarts a container.
func (c *Client) RestartContainer(ctx context.Context, id string) error {
	return c.doNoContent(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/restart", nil)
}

// PauseContainer pauses processes within a running container.
func (c *Client) PauseContainer(ctx context.Context, id string) error {
	return c.doNoContent(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/pause", nil)
}

// UnpauseContainer resumes a paused container.
func (c *Client) UnpauseContainer(ctx context.Context, id string) error {
	return c.doNoContent(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/unpause", nil)
}

// RemoveContainer deletes a container (optionally forcing removal of running ones).
func (c *Client) RemoveContainer(ctx context.Context, id string, force bool) error {
	q := ""
	if force {
		q = "?force=1"
	}
	return c.doNoContent(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id)+q, nil)
}

// DisconnectNetwork disconnects a container from a network.
func (c *Client) DisconnectNetwork(ctx context.Context, netID, containerID string) error {
	payload, err := json.Marshal(struct {
		Container string
		Force     bool
	}{Container: containerID, Force: true})
	if err != nil {
		return err
	}
	return c.doNoContent(ctx, http.MethodPost, "/networks/"+url.PathEscape(netID)+"/disconnect", bytes.NewReader(payload))
}

// PruneNetworks deletes all unused networks.
func (c *Client) PruneNetworks(ctx context.Context) error {
	return c.doNoContent(ctx, http.MethodPost, "/networks/prune", nil)
}

// RemoveVolume removes a named volume.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	return c.doNoContent(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), nil)
}

// PruneVolumes deletes all unused anonymous/named volumes and returns bytes reclaimed.
func (c *Client) PruneVolumes(ctx context.Context) (uint64, error) {
	body, err := c.doRequest(ctx, http.MethodPost, "/volumes/prune", nil)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	var res struct {
		SpaceReclaimed uint64 `json:"SpaceReclaimed"`
	}
	if err := json.NewDecoder(io.LimitReader(body, maxJSONResponseBytes)).Decode(&res); err != nil && err != io.EOF {
		return 0, fmt.Errorf("docker: decode volumes prune: %w", err)
	}
	return res.SpaceReclaimed, nil
}

// PullImage pulls an image reference from a registry, forwarding best-effort
// credentials from ~/.docker/config.json and checking the NDJSON response stream
// for daemon-side errors reported inside a 200 OK body.
func (c *Client) PullImage(ctx context.Context, ref string) error {
	path := "/images/create?fromImage=" + url.QueryEscape(ref)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, nil)
	if err != nil {
		return err
	}
	if auth := lookupRegistryAuth(ref); auth != "" {
		req.Header.Set("X-Registry-Auth", auth)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("docker: %s: %w", c.endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		var body struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
		return &APIError{Status: resp.StatusCode, Message: body.Message}
	}

	dec := json.NewDecoder(io.LimitReader(resp.Body, maxJSONResponseBytes))
	for {
		var frame struct {
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if err := dec.Decode(&frame); err != nil {
			if err == io.EOF {
				return nil
			}
			return fmt.Errorf("docker: pull %s: %w", ref, err)
		}
		if msg := strings.TrimSpace(frame.Error); msg != "" {
			return fmt.Errorf("docker pull %s: %s", ref, msg)
		}
		if msg := strings.TrimSpace(frame.ErrorDetail.Message); msg != "" {
			return fmt.Errorf("docker pull %s: %s", ref, msg)
		}
	}
}

func lookupRegistryAuth(ref string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return lookupRegistryAuthFromFile(filepath.Join(home, ".docker", "config.json"), ref)
}

func lookupRegistryAuthFromFile(configPath, ref string) string {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return ""
	}
	var cfg struct {
		Auths map[string]struct {
			Auth          string `json:"auth"`
			Username      string `json:"username"`
			Password      string `json:"password"`
			IdentityToken string `json:"identitytoken"`
		} `json:"auths"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil || len(cfg.Auths) == 0 {
		return ""
	}

	registry := registryFromRef(ref)
	candidates := []string{registry}
	if registry == "index.docker.io" || registry == "docker.io" {
		candidates = append(candidates, "https://index.docker.io/v1/", "index.docker.io", "docker.io")
	} else {
		candidates = append(candidates, "https://"+registry, "https://"+registry+"/v1/", "https://"+registry+"/v2/")
	}

	for _, key := range candidates {
		entry, ok := cfg.Auths[key]
		if !ok {
			continue
		}
		var payload map[string]string
		switch {
		case entry.IdentityToken != "":
			payload = map[string]string{
				"identitytoken": entry.IdentityToken,
				"serveraddress": registry,
			}
		case entry.Auth != "":
			decoded, err := base64.StdEncoding.DecodeString(entry.Auth)
			if err != nil {
				continue
			}
			user, pass, ok := strings.Cut(string(decoded), ":")
			if !ok {
				continue
			}
			payload = map[string]string{
				"username":      user,
				"password":      pass,
				"serveraddress": registry,
			}
		case entry.Username != "" || entry.Password != "":
			payload = map[string]string{
				"username":      entry.Username,
				"password":      entry.Password,
				"serveraddress": registry,
			}
		default:
			continue
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			continue
		}
		return base64.URLEncoding.EncodeToString(raw)
	}
	return ""
}

func registryFromRef(ref string) string {
	first, _, hasSlash := strings.Cut(ref, "/")
	if !hasSlash || (!strings.ContainsRune(first, '.') && !strings.ContainsRune(first, ':') && first != "localhost") {
		return "index.docker.io"
	}
	return first
}

// RemoveImage deletes an image by ID or tag.
func (c *Client) RemoveImage(ctx context.Context, id string) error {
	return c.doNoContent(ctx, http.MethodDelete, "/images/"+url.PathEscape(id), nil)
}

// PruneImages deletes dangling images and returns bytes reclaimed.
func (c *Client) PruneImages(ctx context.Context) (uint64, error) {
	body, err := c.doRequest(ctx, http.MethodPost, "/images/prune", nil)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	var res struct {
		SpaceReclaimed uint64 `json:"SpaceReclaimed"`
	}
	if err := json.NewDecoder(io.LimitReader(body, maxJSONResponseBytes)).Decode(&res); err != nil && err != io.EOF {
		return 0, fmt.Errorf("docker: decode images prune: %w", err)
	}
	return res.SpaceReclaimed, nil
}

// ContainerTop returns the running process table inside a container (capped to 32 rows).
func (c *Client) ContainerTop(ctx context.Context, idOrName string) (titles []string, rows [][]string, err error) {
	var raw struct {
		Titles    []string   `json:"Titles"`
		Processes [][]string `json:"Processes"`
	}
	if err := c.getJSON(ctx, "/containers/"+url.PathEscape(idOrName)+"/top", &raw); err != nil {
		return nil, nil, err
	}
	procs := raw.Processes
	if len(procs) > maxTopRows {
		procs = procs[:maxTopRows]
	}
	for i := range procs {
		for j := range procs[i] {
			procs[i][j] = SanitizeLine(procs[i][j])
		}
	}
	return raw.Titles, procs, nil
}

// DiskUsage returns a compact summary of Docker daemon storage usage.
func (c *Client) DiskUsage(ctx context.Context) (SystemDF, error) {
	var raw struct {
		LayersSize int64 `json:"LayersSize"`
		Images     []struct {
			Size       int64 `json:"Size"`
			Containers int64 `json:"Containers"`
		} `json:"Images"`
		Containers []struct {
			SizeRw int64 `json:"SizeRw"`
		} `json:"Containers"`
		Volumes []struct {
			UsageData struct {
				Size int64 `json:"Size"`
			} `json:"UsageData"`
		} `json:"Volumes"`
		BuildCache []struct {
			Size int64 `json:"Size"`
		} `json:"BuildCache"`
	}
	if err := c.getJSON(ctx, "/system/df", &raw); err != nil {
		return SystemDF{}, err
	}
	df := SystemDF{
		LayersSize:      raw.LayersSize,
		ImagesCount:     len(raw.Images),
		ContainersCount: len(raw.Containers),
		VolumesCount:    len(raw.Volumes),
	}
	for _, img := range raw.Images {
		if img.Size > 0 {
			df.ImagesSize += img.Size
			if img.Containers <= 0 {
				df.ReclaimableImages += img.Size
			}
		}
	}
	for _, ct := range raw.Containers {
		if ct.SizeRw > 0 {
			df.ContainersSize += ct.SizeRw
		}
	}
	for _, v := range raw.Volumes {
		if v.UsageData.Size > 0 {
			df.VolumesSize += v.UsageData.Size
		}
	}
	for _, bc := range raw.BuildCache {
		if bc.Size > 0 {
			df.BuildCacheSize += bc.Size
		}
	}
	return df, nil
}
