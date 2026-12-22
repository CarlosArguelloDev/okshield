// Command okshield is a fast, lightweight pure-Go TUI for Docker
// infrastructure inspection and deterministic log clustering.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/CarlosArguelloDev/okshield/internal/docker"
	"github.com/CarlosArguelloDev/okshield/internal/summarizer"
	"github.com/CarlosArguelloDev/okshield/internal/tui"
	"github.com/CarlosArguelloDev/okshield/internal/version"
)

const pulseWorkers = 8

type pulseClient interface {
	ListContainers(ctx context.Context) ([]docker.Container, error)
	InspectContainer(ctx context.Context, idOrName string) (docker.ContainerDetail, error)
	ContainerStats(ctx context.Context, idOrName string) (docker.Stats, error)
	ContainerLogs(ctx context.Context, idOrName string, tail int) ([]string, error)
}

type pulseOptions struct {
	format        string
	container     string
	unhealthyOnly bool
	timeout       time.Duration
	tail          int
	cpuThreshold  float64
	memThreshold  float64
}

func main() {
	showVersion := flag.Bool("version", false, "print build information and exit")
	oneShot := flag.Bool("pulse", false, "run deterministic /whatsup report once and exit")
	format := flag.String("format", "text", "output format for -pulse (text or json)")
	containerFilter := flag.String("container", "", "substring filter on container name for -pulse")
	unhealthyOnly := flag.Bool("unhealthy-only", false, "only include degraded or failed containers in -pulse")
	dockerHost := flag.String("docker-host", os.Getenv("DOCKER_HOST"), "Docker daemon endpoint (unix://, tcp://, https://, ssh://, npipe://)")
	dockerContext := flag.String("context", os.Getenv("DOCKER_CONTEXT"), "Docker CLI context name")
	readOnly := flag.Bool("readonly", false, "disable mutating Docker actions in the TUI")
	noMouse := flag.Bool("no-mouse", false, "disable mouse capture (allows native terminal selection)")
	noColor := flag.Bool("no-color", false, "disable ANSI colors (also respects NO_COLOR)")
	interval := flag.Duration("interval", time.Second, "live metrics polling interval")
	timeout := flag.Duration("timeout", 20*time.Second, "timeout for -pulse and /whatsup scans")
	tail := flag.Int("tail", 200, "number of log lines analyzed per container in -pulse")
	cpuThreshold := flag.Float64("cpu-threshold", summarizer.HighCPUThreshold, "normalized CPU % anomaly threshold")
	memThreshold := flag.Float64("mem-threshold", summarizer.HighMemThreshold, "RAM % anomaly threshold")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.String())
		return
	}

	if *noColor || os.Getenv("NO_COLOR") != "" {
		_ = os.Setenv("NO_COLOR", "1")
		_ = os.Setenv("CLICOLOR", "0")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	tlsVerify := os.Getenv("DOCKER_TLS_VERIFY") != "" && os.Getenv("DOCKER_TLS_VERIFY") != "0"
	cli, err := docker.NewClientWithConfig(docker.ClientConfig{
		Host:      *dockerHost,
		Context:   *dockerContext,
		CertPath:  os.Getenv("DOCKER_CERT_PATH"),
		TLSVerify: tlsVerify,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "okshield:", err)
		os.Exit(2)
	}
	defer cli.Close()

	if *oneShot {
		code, err := runOneShot(ctx, cli, os.Stdout, pulseOptions{
			format:        strings.ToLower(strings.TrimSpace(*format)),
			container:     strings.TrimSpace(*containerFilter),
			unhealthyOnly: *unhealthyOnly,
			timeout:       *timeout,
			tail:          *tail,
			cpuThreshold:  *cpuThreshold,
			memThreshold:  *memThreshold,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "okshield:", err)
			os.Exit(2)
		}
		if code != 0 {
			os.Exit(code)
		}
		return
	}

	customHost := ""
	if *dockerHost != "" || *dockerContext != "" {
		customHost = cli.Endpoint().String()
	}

	teaOpts := []tea.ProgramOption{tea.WithAltScreen()}
	if !*noMouse {
		teaOpts = append(teaOpts, tea.WithMouseCellMotion())
	}
	p := tea.NewProgram(tui.New(tui.Options{
		Ctx:             ctx,
		Docker:          cli,
		ReadOnly:        *readOnly,
		DockerHost:      customHost,
		MetricsInterval: *interval,
		CPUThreshold:    *cpuThreshold,
		MemThreshold:    *memThreshold,
		PulseTimeout:    *timeout,
	}), teaOpts...)
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "okshield:", err)
		os.Exit(1)
	}
}

func runOneShot(parent context.Context, cli pulseClient, w io.Writer, opts pulseOptions) (int, error) {
	if opts.format == "" {
		opts.format = "text"
	}
	if opts.format != "text" && opts.format != "json" {
		return 2, fmt.Errorf("invalid -format %q (expected text or json)", opts.format)
	}
	if opts.timeout <= 0 {
		opts.timeout = 20 * time.Second
	}
	if opts.tail <= 0 {
		opts.tail = 200
	}

	ctx, cancel := context.WithTimeout(parent, opts.timeout)
	defer cancel()

	containers, err := cli.ListContainers(ctx)
	if err != nil {
		return 2, err
	}

	if opts.container != "" {
		q := strings.ToLower(opts.container)
		filtered := make([]docker.Container, 0, len(containers))
		for _, c := range containers {
			if strings.Contains(strings.ToLower(c.Name), q) {
				filtered = append(filtered, c)
			}
		}
		containers = filtered
	}

	inputs := make([]summarizer.ContainerInput, len(containers))
	if len(containers) > 0 {
		workers := min(pulseWorkers, len(containers))
		jobs := make(chan int, len(containers))
		for i := range containers {
			jobs <- i
		}
		close(jobs)

		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for idx := range jobs {
					c := containers[idx]
					var d docker.ContainerDetail
					var dErr error
					var st docker.Stats
					var logs []string

					var inner sync.WaitGroup
					inner.Add(1)
					go func() {
						defer inner.Done()
						d, dErr = cli.InspectContainer(ctx, c.ID)
					}()
					if c.State == "running" {
						inner.Add(1)
						go func() {
							defer inner.Done()
							st, _ = cli.ContainerStats(ctx, c.ID)
						}()
					}
					inner.Add(1)
					go func() {
						defer inner.Done()
						logs, _ = cli.ContainerLogs(ctx, c.ID, opts.tail)
					}()
					inner.Wait()

					if dErr != nil {
						d = docker.ContainerDetail{Container: c, ExitCode: c.ExitCode(), Running: c.State == "running"}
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
	}

	rep := summarizer.AnalyzeWithOptions(inputs, summarizer.AnalyzeOptions{
		MaxClusters:  5,
		CPUThreshold: opts.cpuThreshold,
		MemThreshold: opts.memThreshold,
	})

	if opts.unhealthyOnly {
		kept := make([]summarizer.ContainerPulse, 0, len(rep.Containers))
		for _, cp := range rep.Containers {
			if !cp.Healthy {
				kept = append(kept, cp)
			}
		}
		rep.Containers = kept
	}

	if opts.format == "json" {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return 2, err
		}
	} else {
		fmt.Fprintf(w, "=== OKSHIELD /WHATSUP (%d total: %d running, %d degraded, %d failed, %d stopped) ===\n",
			rep.Total, rep.Running, rep.Degraded, rep.Failed, rep.Stopped)
		for _, cp := range rep.Containers {
			fmt.Fprintf(w, "- %s [%s] healthy=%v anomalies=%v\n", cp.Name, cp.State, cp.Healthy, cp.Anomalies)
			for _, cl := range cp.TopClusters {
				fmt.Fprintf(w, "    [%s] x%d: %s\n", cl.Severity, cl.Count, cl.Template)
			}
		}
	}

	switch {
	case rep.Failed > 0:
		return 2, nil
	case rep.Degraded > 0:
		return 1, nil
	default:
		return 0, nil
	}
}
