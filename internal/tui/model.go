package tui

import (
	"context"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"

	"github.com/CarlosArguelloDev/okshield/internal/docker"
	"github.com/CarlosArguelloDev/okshield/internal/summarizer"
)

var zoneInitOnce sync.Once

func initZone() {
	zoneInitOnce.Do(zone.NewGlobal)
}

func init() {
	initZone()
}

// View is the infrastructure resource shown in the sidebar.
type View int

const (
	ViewContainers View = iota
	ViewNetworks
	ViewVolumes
	ViewImages
)

var viewNames = [...]string{"Containers", "Networks", "Volumes", "Images"}

func (v View) String() string { return viewNames[v] }

// Tab is the active pane on the right side of the split view.
type Tab int

const (
	TabSummary Tab = iota
	TabMetrics
	TabDetails
	TabLogs
	tabCount
)

var tabNames = [...]string{"Summary", "Metrics", "Details", "Logs"}

func (t Tab) String() string { return tabNames[t] }

// Focus identifies which region receives keyboard input.
type Focus int

const (
	FocusSidebar Focus = iota
	FocusMain
	FocusProcesses
	FocusMetadata
	FocusCommand
)

const focusPaneCount = 4

// memTickInterval is how often the self-memory badge is refreshed.
const memTickInterval = time.Second

// memTickMsg carries a fresh sample of OkShield's own heap usage.
type memTickMsg struct{ alloc uint64 }

// ConnState is a coarse status for external backends shown in the header.
type ConnState int

const (
	ConnUnknown ConnState = iota
	ConnUp
	ConnDown
)

// Options configures the root model.
type Options struct {
	// Ctx bounds every background request; cancel it to stop all I/O.
	Ctx context.Context
	// Docker is the Engine API client (nil disables Docker features).
	Docker DockerAPI
	// ReadOnly disables all mutating Docker actions.
	ReadOnly bool
	// DockerHost is passed to `docker -H` when opening an interactive shell.
	DockerHost string
	// MetricsInterval controls the live stats polling cadence (default 1s).
	MetricsInterval time.Duration
	// CPUThreshold and MemThreshold configure /whatsup anomaly detection (default 85%).
	CPUThreshold float64
	MemThreshold float64
	// PulseTimeout bounds each /whatsup scan (default 20s).
	PulseTimeout time.Duration
}

// Model is the root Bubble Tea model of OkShield.
type Model struct {
	styles Styles
	width  int
	height int

	ctx             context.Context
	api             DockerAPI
	readOnly        bool
	dockerHost      string
	metricsInterval time.Duration
	cpuThreshold    float64
	memThreshold    float64
	pulseTimeout    time.Duration

	hostname string
	memAlloc uint64
	docker   ConnState

	view          View
	tab           Tab
	focus         Focus
	cursor        int
	actionCursor  int
	disconnectIdx int
	metricKind    MetricKind
	mainScroll    int
	procScroll    int
	metaScroll    int

	containers []docker.Container
	networks   []docker.Network
	volumes    []docker.Volume
	images     []docker.Image
	detail     docker.ContainerDetail // inspect of the selected container
	stats      docker.Stats
	logs       []string
	clusters   []summarizer.LogCluster
	detailErr  error
	history    map[string]*MetricSeries
	cpuBar     progress.Model
	memBar     progress.Model

	pulse    summarizer.Report
	hasPulse bool

	resourcesInFlight bool
	detailInFlight    bool
	metricsInFlight   bool
	detailSeq         int
	metricsSeq        int
	detailCancel      context.CancelFunc
	metricsCancel     context.CancelFunc

	input          textinput.Model
	status         string
	toast          string
	flashBtn       string
	toastSeq       int
	pendingConfirm string
	pendingLabel   string
	showHelp       bool
}

// New builds the root model.
func New(opts Options) Model {
	if opts.Ctx == nil {
		opts.Ctx = context.Background()
	}
	if opts.MetricsInterval <= 0 {
		opts.MetricsInterval = metricsInterval
	}
	if opts.CPUThreshold <= 0 {
		opts.CPUThreshold = summarizer.HighCPUThreshold
	}
	if opts.MemThreshold <= 0 {
		opts.MemThreshold = summarizer.HighMemThreshold
	}
	if opts.PulseTimeout <= 0 {
		opts.PulseTimeout = defaultPulseTimeout
	}
	ti := textinput.New()
	ti.Prompt = "> "
	ti.Placeholder = "type /help to see commands"
	ti.CharLimit = 128

	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}

	s := DefaultStyles()
	ti.PromptStyle = s.Prompt
	ti.PlaceholderStyle = s.Muted

	cpuBar := progress.New(
		progress.WithSolidFill(string(ColorFocus)),
		progress.WithoutPercentage(),
		progress.WithWidth(14),
	)
	memBar := progress.New(
		progress.WithSolidFill(string(ColorAccent)),
		progress.WithoutPercentage(),
		progress.WithWidth(14),
	)

	return Model{
		styles:            s,
		ctx:               opts.Ctx,
		api:               opts.Docker,
		readOnly:          opts.ReadOnly,
		dockerHost:        opts.DockerHost,
		metricsInterval:   opts.MetricsInterval,
		cpuThreshold:      opts.CPUThreshold,
		memThreshold:      opts.MemThreshold,
		pulseTimeout:      opts.PulseTimeout,
		hostname:          host,
		history:           make(map[string]*MetricSeries),
		cpuBar:            cpuBar,
		memBar:            memBar,
		input:             ti,
		status:            "connecting to docker…",
		resourcesInFlight: opts.Docker != nil,
	}
}

// Init starts background ticks and the first infrastructure snapshot.
func (m Model) Init() tea.Cmd {
	return tea.Batch(sampleMem(), scheduleRefresh(), scheduleMetrics(m.metricsInterval), textinput.Blink, fetchResources(m.ctx, m.api))
}

// sampleMem schedules the next self-memory sample. runtime.ReadMemStats is
// executed inside the Cmd goroutine, never in Update.
func sampleMem() tea.Cmd {
	return tea.Tick(memTickInterval, func(time.Time) tea.Msg {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return memTickMsg{alloc: ms.Alloc}
	})
}

// itemCount returns the number of rows in the active sidebar view.
// In ViewContainers, row 0 is the "General" (all containers) option when containers exist.
func (m Model) itemCount() int {
	switch m.view {
	case ViewNetworks:
		return len(m.networks)
	case ViewVolumes:
		return len(m.volumes)
	case ViewImages:
		return len(m.images)
	default:
		if len(m.containers) == 0 {
			return 0
		}
		return len(m.containers) + 1
	}
}

// selectedContainer returns the highlighted container, if any.
// Row 0 in ViewContainers represents "General" (all containers).
func (m Model) selectedContainer() (docker.Container, bool) {
	if m.view != ViewContainers || m.cursor <= 0 || m.cursor > len(m.containers) {
		return docker.Container{}, false
	}
	return m.containers[m.cursor-1], true
}

// clampCursor keeps the cursor inside the active list.
func (m *Model) clampCursor() {
	if n := m.itemCount(); m.cursor >= n {
		m.cursor = n - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

const maxHistoryContainers = 128

func (m *Model) cancelSelectionRequests() {
	if m.detailCancel != nil {
		m.detailCancel()
		m.detailCancel = nil
	}
	if m.metricsCancel != nil {
		m.metricsCancel()
		m.metricsCancel = nil
	}
	m.detailInFlight = false
	m.metricsInFlight = false
}

// detailCmd cancels any previous detail fetch and requests fresh inspect and
// logs data for the current selection.
func (m *Model) detailCmd() tea.Cmd {
	c, ok := m.selectedContainer()
	if !ok || m.api == nil {
		if m.detailCancel != nil {
			m.detailCancel()
			m.detailCancel = nil
		}
		m.detailInFlight = false
		return nil
	}
	if m.detailCancel != nil {
		m.detailCancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.detailCancel = cancel
	m.detailSeq++
	m.detailInFlight = true
	return fetchDetail(ctx, m.api, c.ID, m.detailSeq)
}

// metricsCmd polls live stats for the selected container (or the first running
// container when General is selected), cancelling any previous in-flight sample.
func (m *Model) metricsCmd() tea.Cmd {
	targetID := ""
	if c, ok := m.selectedContainer(); ok {
		if c.State == "running" {
			targetID = c.ID
		}
	} else {
		for _, c := range m.containers {
			if c.State == "running" {
				targetID = c.ID
				break
			}
		}
	}
	if targetID == "" || m.api == nil {
		if m.metricsCancel != nil {
			m.metricsCancel()
			m.metricsCancel = nil
		}
		m.metricsInFlight = false
		return nil
	}
	if _, ok := m.api.(TelemetryAPI); !ok {
		return nil
	}
	if m.metricsCancel != nil {
		m.metricsCancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.metricsCancel = cancel
	m.metricsSeq++
	m.metricsInFlight = true
	return fetchMetrics(ctx, m.api, targetID, m.metricsSeq)
}

// recordMetrics stores a live CPU/RAM/Net sample in the bounded ring buffer,
// pruning removed containers or the oldest entry instead of wiping all history.
func (m *Model) recordMetrics(id string, st docker.Stats, at time.Time) {
	if id == "" {
		return
	}
	if m.history == nil {
		m.history = make(map[string]*MetricSeries)
	}
	series, ok := m.history[id]
	if !ok {
		if len(m.history) >= maxHistoryContainers {
			m.evictHistory()
		}
		series = &MetricSeries{}
		m.history[id] = series
	}
	series.PushFull(st.CPUPercent, st.MemPercent, st.NetRxBytes, st.NetTxBytes, st.BlkReadBytes, st.BlkWriteBytes, at)
}

func (m *Model) evictHistory() {
	if len(m.containers) > 0 {
		live := make(map[string]struct{}, len(m.containers))
		for _, c := range m.containers {
			live[c.ID] = struct{}{}
		}
		for id := range m.history {
			if _, ok := live[id]; !ok {
				delete(m.history, id)
			}
		}
	}
	if len(m.history) < maxHistoryContainers {
		return
	}
	var oldestID string
	var oldestTime time.Time
	first := true
	for id, s := range m.history {
		if first || s.lastSample.Before(oldestTime) {
			oldestID = id
			oldestTime = s.lastSample
			first = false
		}
	}
	if oldestID != "" {
		delete(m.history, oldestID)
	}
}
