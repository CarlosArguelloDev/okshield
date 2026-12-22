package docker

import (
	"context"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// HealthCheckEntry captures one healthcheck probe result from State.Health.Log.
type HealthCheckEntry struct {
	ExitCode int
	Output   string
	End      time.Time
}

// ContainerDetail adds runtime state, diagnostics, and resource limits to
// Container. It is the primary input of the anomaly correlator and details view.
type ContainerDetail struct {
	Container

	Running      bool
	Restarting   bool
	OOMKilled    bool
	Dead         bool
	ExitCode     int
	Error        string
	StartedAt    time.Time
	FinishedAt   time.Time
	RestartCount int
	Health       string // healthy, unhealthy, starting or "" if no healthcheck
	HealthLog    []HealthCheckEntry

	RestartPolicy string
	MemoryLimit   int64 // bytes, 0 = unlimited
	NanoCPUs      int64 // 1e9 = 1 CPU, 0 = unlimited
	Entrypoint    []string
	Cmd           []string
	WorkingDir    string
	User          string
	LogDriver     string
	Labels        map[string]string
	EnvCount      int
	EnvRedacted   []string // up to maxRedactedEnv entries with sensitive values masked
}

const (
	maxHealthLogEntries = 3
	maxHealthOutputLen  = 200
	maxRedactedEnv      = 64
)

var sensitiveEnvTokens = []string{
	"PASS", "SECRET", "TOKEN", "KEY", "CREDENTIAL",
	"AUTH", "PRIVATE", "DSN", "COOKIE", "JWT",
	"BEARER", "SALT", "CONNECTION",
}

type apiInspect struct {
	ID      string `json:"Id"`
	Name    string `json:"Name"`
	Created string `json:"Created"`
	State   struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		Restarting bool   `json:"Restarting"`
		OOMKilled  bool   `json:"OOMKilled"`
		Dead       bool   `json:"Dead"`
		ExitCode   int    `json:"ExitCode"`
		Error      string `json:"Error"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Health     *struct {
			Status string `json:"Status"`
			Log    []struct {
				End      string `json:"End"`
				ExitCode int    `json:"ExitCode"`
				Output   string `json:"Output"`
			} `json:"Log"`
		} `json:"Health"`
	} `json:"State"`
	RestartCount int    `json:"RestartCount"`
	Image        string `json:"Image"`
	Config       struct {
		Image      string            `json:"Image"`
		Env        []string          `json:"Env"`
		Entrypoint []string          `json:"Entrypoint"`
		Cmd        []string          `json:"Cmd"`
		WorkingDir string            `json:"WorkingDir"`
		User       string            `json:"User"`
		Labels     map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		Memory        int64 `json:"Memory"`
		NanoCpus      int64 `json:"NanoCpus"`
		CpuQuota      int64 `json:"CpuQuota"`
		CpuPeriod     int64 `json:"CpuPeriod"`
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
		LogConfig struct {
			Type string `json:"Type"`
		} `json:"LogConfig"`
	} `json:"HostConfig"`
	Mounts          []apiMount `json:"Mounts"`
	NetworkSettings struct {
		Ports    map[string][]struct{ HostIP, HostPort string } `json:"Ports"`
		Networks map[string]apiEndpoint                         `json:"Networks"`
	} `json:"NetworkSettings"`
}

// InspectContainer returns detailed state and sanitized diagnostics for a
// container id or name.
func (c *Client) InspectContainer(ctx context.Context, idOrName string) (ContainerDetail, error) {
	var r apiInspect
	if err := c.getJSON(ctx, "/containers/"+url.PathEscape(idOrName)+"/json", &r); err != nil {
		return ContainerDetail{}, err
	}
	nanoCPUs := r.HostConfig.NanoCpus
	if nanoCPUs == 0 && r.HostConfig.CpuQuota > 0 && r.HostConfig.CpuPeriod > 0 {
		nanoCPUs = (r.HostConfig.CpuQuota * 1_000_000_000) / r.HostConfig.CpuPeriod
	}
	d := ContainerDetail{
		Container: Container{
			ID:             r.ID,
			Name:           containerName([]string{r.Name}),
			Image:          r.Config.Image,
			ImageID:        r.Image,
			ComposeProject: r.Config.Labels["com.docker.compose.project"],
			ComposeService: r.Config.Labels["com.docker.compose.service"],
			State:          r.State.Status,
			Created:        parseTime(r.Created),
			Ports:          mapInspectPorts(r.NetworkSettings.Ports),
			Mounts:         mapMounts(r.Mounts),
			Networks:       mapEndpoints(r.NetworkSettings.Networks),
		},
		Running:       r.State.Running,
		Restarting:    r.State.Restarting,
		OOMKilled:     r.State.OOMKilled,
		Dead:          r.State.Dead,
		ExitCode:      r.State.ExitCode,
		Error:         r.State.Error,
		StartedAt:     parseTime(r.State.StartedAt),
		FinishedAt:    parseTime(r.State.FinishedAt),
		RestartCount:  r.RestartCount,
		RestartPolicy: r.HostConfig.RestartPolicy.Name,
		MemoryLimit:   r.HostConfig.Memory,
		NanoCPUs:      nanoCPUs,
		Entrypoint:    r.Config.Entrypoint,
		Cmd:           r.Config.Cmd,
		WorkingDir:    r.Config.WorkingDir,
		User:          r.Config.User,
		LogDriver:     r.HostConfig.LogConfig.Type,
		Labels:        r.Config.Labels,
		EnvCount:      len(r.Config.Env),
		EnvRedacted:   redactEnvList(r.Config.Env),
	}
	if r.State.Health != nil {
		d.Health = r.State.Health.Status
		logs := r.State.Health.Log
		if len(logs) > maxHealthLogEntries {
			logs = logs[len(logs)-maxHealthLogEntries:]
		}
		if len(logs) > 0 {
			d.HealthLog = make([]HealthCheckEntry, len(logs))
			for i, entry := range logs {
				out := SanitizeLine(strings.TrimSpace(strings.ReplaceAll(entry.Output, "\r\n", " ")))
				out = strings.ReplaceAll(out, "\n", " ")
				if len(out) > maxHealthOutputLen {
					out = out[:maxHealthOutputLen] + "…"
				}
				d.HealthLog[i] = HealthCheckEntry{
					ExitCode: entry.ExitCode,
					Output:   out,
					End:      parseTime(entry.End),
				}
			}
		}
	}
	return d, nil
}

func mapInspectPorts(raw map[string][]struct{ HostIP, HostPort string }) []Port {
	if len(raw) == 0 {
		return nil
	}
	out := make([]Port, 0, len(raw))
	for spec, bindings := range raw {
		portStr, proto, ok := strings.Cut(spec, "/")
		if !ok {
			proto = "tcp"
		}
		priv, err := strconv.ParseUint(portStr, 10, 16)
		if err != nil {
			continue
		}
		if len(bindings) == 0 {
			out = append(out, Port{Private: uint16(priv), Proto: proto})
			continue
		}
		for _, b := range bindings {
			pub, _ := strconv.ParseUint(b.HostPort, 10, 16)
			out = append(out, Port{
				IP:      b.HostIP,
				Private: uint16(priv),
				Public:  uint16(pub),
				Proto:   proto,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Private != out[j].Private {
			return out[i].Private < out[j].Private
		}
		if out[i].Proto != out[j].Proto {
			return out[i].Proto < out[j].Proto
		}
		if out[i].Public != out[j].Public {
			return out[i].Public < out[j].Public
		}
		return out[i].IP < out[j].IP
	})
	return out
}

func redactEnvList(env []string) []string {
	if len(env) == 0 {
		return nil
	}
	limit := min(len(env), maxRedactedEnv)
	out := make([]string, 0, limit)
	for _, kv := range env[:limit] {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, SanitizeLine(kv))
			continue
		}
		if isSensitiveEnv(k, v) {
			out = append(out, k+"=***")
		} else {
			out = append(out, k+"="+SanitizeLine(v))
		}
	}
	sort.Strings(out)
	return out
}

func isSensitiveEnv(key, val string) bool {
	upper := strings.ToUpper(key)
	for _, tok := range sensitiveEnvTokens {
		if strings.Contains(upper, tok) {
			return true
		}
	}
	// Redact connection URIs carrying embedded user:pass@host credentials.
	if schemeIdx := strings.Index(val, "://"); schemeIdx >= 0 {
		rest := val[schemeIdx+3:]
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			rest = rest[:slash]
		}
		if strings.ContainsRune(rest, '@') {
			return true
		}
	}
	return false
}

// parseTime parses Docker RFC3339Nano timestamps; zero values
// ("0001-01-01T00:00:00Z") and errors map to time.Time{}.
func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() <= 1 {
		return time.Time{}
	}
	return t
}
