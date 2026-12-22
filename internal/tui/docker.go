package tui

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/CarlosArguelloDev/okshield/internal/docker"
	"github.com/CarlosArguelloDev/okshield/internal/summarizer"
)

// DockerAPI is the subset of the Docker client used by the TUI. It allows
// tests to inject fakes.
type DockerAPI interface {
	ListContainers(ctx context.Context) ([]docker.Container, error)
	ListNetworks(ctx context.Context) ([]docker.Network, error)
	ListVolumes(ctx context.Context) ([]docker.Volume, error)
	ListImages(ctx context.Context) ([]docker.Image, error)
	InspectContainer(ctx context.Context, idOrName string) (docker.ContainerDetail, error)
}

// TelemetryAPI optionally exposes ContainerStats and ContainerLogs when the
// underlying client supports them.
type TelemetryAPI interface {
	ContainerStats(ctx context.Context, idOrName string) (docker.Stats, error)
	ContainerLogs(ctx context.Context, idOrName string, tail int) ([]string, error)
}

// TopAPI optionally exposes running container process listings.
type TopAPI interface {
	ContainerTop(ctx context.Context, idOrName string) (titles []string, rows [][]string, err error)
}

// EventsAPI optionally exposes Docker's real-time /events stream.
type EventsAPI interface {
	StreamEvents(ctx context.Context, out chan<- docker.Event) error
}

// LogStreamAPI optionally exposes live follow log streaming.
type LogStreamAPI interface {
	StreamLogs(ctx context.Context, idOrName string, tail int, timestamps bool, out chan<- docker.LogEntry) error
}

// ActionAPI optionally exposes lifecycle and resource mutation calls.
type ActionAPI interface {
	StartContainer(ctx context.Context, id string) error
	StopContainer(ctx context.Context, id string) error
	RestartContainer(ctx context.Context, id string) error
	PauseContainer(ctx context.Context, id string) error
	UnpauseContainer(ctx context.Context, id string) error
	RemoveContainer(ctx context.Context, id string, force bool) error
	DisconnectNetwork(ctx context.Context, netID, containerID string) error
	PruneNetworks(ctx context.Context) error
	RemoveVolume(ctx context.Context, name string) error
	PullImage(ctx context.Context, ref string) error
	RemoveImage(ctx context.Context, id string) error
}

// ExtraActionAPI optionally exposes Kill and Prune operations.
type ExtraActionAPI interface {
	KillContainer(ctx context.Context, id string) error
	PruneImages(ctx context.Context) (uint64, error)
	PruneVolumes(ctx context.Context) (uint64, error)
}

type dockerActionMsg struct {
	label string
	btnID string
	err   error
}

type dockerEventMsg struct {
	event docker.Event
	ok    bool
}

type logEntryMsg struct {
	seq   int
	entry docker.LogEntry
	ok    bool
}

const (
	refreshInterval       = 5 * time.Second
	eventsRefreshInterval = 10 * time.Second
	metricsInterval       = 1 * time.Second
	requestTimeout        = 5 * time.Second
	defaultPulseTimeout   = 20 * time.Second
	pulseWorkers          = 8
)

// resourcesMsg carries a full infrastructure snapshot.
type resourcesMsg struct {
	containers []docker.Container
	networks   []docker.Network
	volumes    []docker.Volume
	images     []docker.Image
	err        error
}

// detailMsg carries the fast inspect, logs, and optional top result for the
// selected container (decoupled from slow 1s ContainerStats snapshots).
type detailMsg struct {
	id        string
	seq       int
	detail    docker.ContainerDetail
	logs      []string
	clusters  []summarizer.LogCluster
	topTitles []string
	topRows   [][]string
	err       error
}

// pulseMsg carries the deterministic /whatsup report across all containers.
type pulseMsg struct {
	report        summarizer.Report
	partialErrors int
	err           error
}

// refreshTickMsg triggers the next periodic snapshot.
type refreshTickMsg struct{}

// metricsTickMsg triggers the asynchronous live metrics sample.
type metricsTickMsg struct{}

// metricsSampleMsg carries a live stats sample for a container.
type metricsSampleMsg struct {
	id    string
	seq   int
	stats docker.Stats
	at    time.Time
	err   error
}

func startEventStream(ctx context.Context, api EventsAPI, ch chan docker.Event) {
	go func() {
		defer close(ch)
		for {
			if ctx.Err() != nil {
				return
			}
			_ = api.StreamEvents(ctx, ch)
			if ctx.Err() != nil {
				return
			}
			t := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
	}()
}

func waitDockerEvent(ch <-chan docker.Event) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		ev, ok := <-ch
		return dockerEventMsg{event: ev, ok: ok}
	}
}

func startLogStream(ctx context.Context, api LogStreamAPI, id string, tail int, timestamps bool, ch chan docker.LogEntry) {
	go func() {
		defer close(ch)
		_ = api.StreamLogs(ctx, id, tail, timestamps, ch)
	}()
}

func waitLogEntry(seq int, ch <-chan docker.LogEntry) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		entry, ok := <-ch
		return logEntryMsg{seq: seq, entry: entry, ok: ok}
	}
}

// fetchResources lists containers, networks, volumes, and images concurrently
// off the UI goroutine.
func fetchResources(parent context.Context, api DockerAPI) tea.Cmd {
	if api == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, requestTimeout)
		defer cancel()
		var m resourcesMsg
		var cErr, nErr, vErr, iErr error
		var wg sync.WaitGroup
		wg.Add(4)
		go func() {
			defer wg.Done()
			m.containers, cErr = api.ListContainers(ctx)
		}()
		go func() {
			defer wg.Done()
			m.networks, nErr = api.ListNetworks(ctx)
		}()
		go func() {
			defer wg.Done()
			m.volumes, vErr = api.ListVolumes(ctx)
		}()
		go func() {
			defer wg.Done()
			m.images, iErr = api.ListImages(ctx)
		}()
		wg.Wait()
		for _, err := range []error{cErr, nErr, vErr, iErr} {
			if err != nil {
				m.err = err
				break
			}
		}
		return m
	}
}

// fetchDetail inspects a single container and fetches its logs (and optional
// top processes when running) concurrently, decoupled from slow 1s stats calls.
func fetchDetail(parent context.Context, api DockerAPI, id string, seq int) tea.Cmd {
	if api == nil || id == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, requestTimeout)
		defer cancel()
		msg := detailMsg{id: id, seq: seq}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := api.InspectContainer(ctx, id)
			msg.detail, msg.err = d, err
			if err == nil && d.Running {
				if topAPI, ok := api.(TopAPI); ok {
					titles, rows, terr := topAPI.ContainerTop(ctx, id)
					if terr == nil {
						msg.topTitles, msg.topRows = titles, rows
					}
				}
			}
		}()
		if tel, ok := api.(TelemetryAPI); ok {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if lines, lerr := tel.ContainerLogs(ctx, id, docker.MaxLogLines); lerr == nil {
					msg.logs = lines
					msg.clusters = summarizer.ClusterLogs(lines)
				}
			}()
		}
		wg.Wait()
		return msg
	}
}

// runPulse executes the deterministic /whatsup engine across all containers
// using default thresholds.
func runPulse(parent context.Context, api DockerAPI, containers []docker.Container, timeout time.Duration) tea.Cmd {
	return runPulseWithOptions(parent, api, containers, timeout, summarizer.AnalyzeOptions{
		MaxClusters:  5,
		CPUThreshold: summarizer.HighCPUThreshold,
		MemThreshold: summarizer.HighMemThreshold,
	})
}

// runPulseWithOptions executes /whatsup with a bounded worker pool and custom thresholds.
func runPulseWithOptions(parent context.Context, api DockerAPI, containers []docker.Container, timeout time.Duration, opts summarizer.AnalyzeOptions) tea.Cmd {
	if api == nil {
		return nil
	}
	if timeout <= 0 {
		timeout = defaultPulseTimeout
	}
	list := append([]docker.Container(nil), containers...)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		if len(list) == 0 {
			var err error
			list, err = api.ListContainers(ctx)
			if err != nil {
				return pulseMsg{err: err}
			}
		}
		inputs := make([]summarizer.ContainerInput, len(list))
		tel, hasTel := api.(TelemetryAPI)
		var partialErrors atomic.Int32

		workers := min(pulseWorkers, max(1, len(list)))
		jobs := make(chan int, len(list))
		for i := range list {
			jobs <- i
		}
		close(jobs)

		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for idx := range jobs {
					c := list[idx]
					var d docker.ContainerDetail
					var dErr error
					var st docker.Stats
					var sErr error
					var logs []string
					var lErr error

					var inner sync.WaitGroup
					inner.Add(1)
					go func() {
						defer inner.Done()
						d, dErr = api.InspectContainer(ctx, c.ID)
					}()
					if hasTel {
						if c.State == "running" {
							inner.Add(1)
							go func() {
								defer inner.Done()
								st, sErr = tel.ContainerStats(ctx, c.ID)
							}()
						}
						inner.Add(1)
						go func() {
							defer inner.Done()
							logs, lErr = tel.ContainerLogs(ctx, c.ID, 200)
						}()
					}
					inner.Wait()

					if dErr != nil {
						partialErrors.Add(1)
						d = docker.ContainerDetail{Container: c, ExitCode: c.ExitCode(), Running: c.State == "running"}
					}
					if sErr != nil || lErr != nil {
						partialErrors.Add(1)
					}
					inputs[idx] = summarizer.ContainerInput{
						Detail: d,
						Stats:  st,
						Logs:   logs,
					}
				}
			}()
		}
		wg.Wait()
		return pulseMsg{
			report:        summarizer.AnalyzeWithOptions(inputs, opts),
			partialErrors: int(partialErrors.Load()),
		}
	}
}

func scheduleRefresh(interval time.Duration) tea.Cmd {
	if interval <= 0 {
		interval = refreshInterval
	}
	return tea.Tick(interval, func(time.Time) tea.Msg { return refreshTickMsg{} })
}

func scheduleMetrics(interval time.Duration) tea.Cmd {
	if interval <= 0 {
		interval = metricsInterval
	}
	return tea.Tick(interval, func(time.Time) tea.Msg { return metricsTickMsg{} })
}

// fetchMetrics collects a non-blocking live stats sample for a container.
func fetchMetrics(parent context.Context, api DockerAPI, id string, seq int) tea.Cmd {
	tel, ok := api.(TelemetryAPI)
	if !ok || id == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, requestTimeout)
		defer cancel()
		st, err := tel.ContainerStats(ctx, id)
		return metricsSampleMsg{id: id, seq: seq, stats: st, at: time.Now(), err: err}
	}
}

// containerHealth maps Docker state to the status glyph classification.
func containerHealth(c docker.Container) Health {
	switch c.State {
	case "running":
		return HealthOK
	case "restarting", "paused", "created":
		return HealthDegraded
	default: // exited, dead, removing
		return HealthError
	}
}
