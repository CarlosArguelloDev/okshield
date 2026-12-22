package tui

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"

	"github.com/CarlosArguelloDev/okshield/internal/docker"
)

const (
	defaultActionTimeout = 15 * time.Second
	stopRestartTimeout   = 25 * time.Second
	pullImageTimeout     = 5 * time.Minute
)

type actionSpec struct {
	id           string
	label        string
	confirmLabel string
	destructive  bool
}

func (m Model) networkContainers(n docker.Network) []docker.Container {
	var out []docker.Container
	for _, c := range m.containers {
		for _, a := range c.Networks {
			if a.Network == n.Name {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

func (m Model) contextActions() (title string, specs []actionSpec) {
	readOnlyOnly := func(all []actionSpec) []actionSpec {
		if !m.readOnly {
			return all
		}
		var safe []actionSpec
		for _, sp := range all {
			if sp.id == "act-inspect" || sp.id == "act-whatsup" {
				safe = append(safe, sp)
			}
		}
		return safe
	}

	switch m.view {
	case ViewNetworks:
		nets := m.filteredNetworks()
		if m.cursor >= 0 && m.cursor < len(nets) {
			n := nets[m.cursor]
			attached := m.networkContainers(n)
			confirmLbl := "Disconnect from " + n.Name
			if len(attached) > 0 {
				idx := m.disconnectIdx % len(attached)
				if idx < 0 {
					idx = 0
				}
				confirmLbl = "Disconnect " + attached[idx].Name + " from " + n.Name
			}
			return "Actions · " + n.Name, readOnlyOnly([]actionSpec{
				{id: "act-inspect", label: "[ " + IconInspect + " Inspect ]"},
				{id: "act-disconnect", label: "[ " + IconDisconnect + " Disconnect ]", confirmLabel: confirmLbl, destructive: true},
				{id: "act-prune-net", label: "[ " + IconTrash + " Prune Unused ]", confirmLabel: "Prune Unused", destructive: true},
			})
		}
		return "Actions", nil

	case ViewVolumes:
		vols := m.filteredVolumes()
		if m.cursor >= 0 && m.cursor < len(vols) {
			v := vols[m.cursor]
			return "Actions · " + v.Name, readOnlyOnly([]actionSpec{
				{id: "act-inspect", label: "[ " + IconInspect + " Inspect ]"},
				{id: "act-remove-vol", label: "[ " + IconTrash + " Remove ]", confirmLabel: "Remove " + v.Name, destructive: true},
				{id: "act-prune-vol", label: "[ " + IconTrash + " Prune Unused ]", confirmLabel: "Prune Unused Volumes", destructive: true},
			})
		}
		return "Actions", nil

	case ViewImages:
		imgs := m.filteredImages()
		if m.cursor >= 0 && m.cursor < len(imgs) {
			img := imgs[m.cursor]
			return "Actions · " + img.DisplayName(), readOnlyOnly([]actionSpec{
				{id: "act-pull-img", label: "[ " + IconDownload + " Pull Latest ]"},
				{id: "act-inspect", label: "[ " + IconInspect + " Inspect ]"},
				{id: "act-remove-img", label: "[ " + IconTrash + " Remove ]", confirmLabel: "Remove " + img.DisplayName(), destructive: true},
				{id: "act-prune-img", label: "[ " + IconTrash + " Prune Unused ]", confirmLabel: "Prune Dangling Images", destructive: true},
			})
		}
		return "Actions", nil

	default:
		if c, ok := m.selectedContainer(); ok {
			title = "Actions · " + c.Name
			rmLabel := "Rm " + c.Name
			if c.State == "running" || c.State == "paused" {
				rmLabel = "Force Rm running " + c.Name
			}
			switch c.State {
			case "running":
				return title, readOnlyOnly([]actionSpec{
					{id: "act-restart", label: "[ " + IconRestart + " Restart ]"},
					{id: "act-stop", label: "[ " + IconStop + " Stop ]"},
					{id: "act-pause", label: "[ " + IconPause + " Pause ]"},
					{id: "act-kill", label: "[ " + IconClose + " Kill ]", confirmLabel: "Kill " + c.Name, destructive: true},
					{id: "act-shell", label: "[ " + IconShell + " Shell ]"},
					{id: "act-rm", label: "[ " + IconTrash + " Rm ]", confirmLabel: rmLabel, destructive: true},
				})
			case "paused":
				return title, readOnlyOnly([]actionSpec{
					{id: "act-unpause", label: "[ " + IconPlay + " Unpause ]"},
					{id: "act-stop", label: "[ " + IconStop + " Stop ]"},
					{id: "act-rm", label: "[ " + IconTrash + " Rm ]", confirmLabel: rmLabel, destructive: true},
				})
			default:
				return title, readOnlyOnly([]actionSpec{
					{id: "act-start", label: "[ " + IconPlay + " Start ]"},
					{id: "act-rm", label: "[ " + IconTrash + " Rm ]", confirmLabel: rmLabel, destructive: true},
				})
			}
		}
		return "Actions", []actionSpec{
			{id: "act-whatsup", label: "[ " + IconStethoscope + " /whatsup ]"},
			{id: "act-inspect", label: "[ " + IconInspect + " Details ]"},
		}
	}
}

func (m Model) renderActionsBox(w, h int) string {
	s := m.styles
	title, specs := m.contextActions()
	if m.readOnly {
		title += " [RO]"
	}
	title = truncate(title, max(7, w-6))

	bodyRows := max(1, h-2)
	contentW := max(1, w-4)

	var body string
	switch {
	case m.pendingConfirm != "":
		prompt := "Confirm " + m.pendingLabel + "?"
		if m.pendingConfirm == "act-disconnect" && m.view == ViewNetworks {
			nets := m.filteredNetworks()
			if m.cursor >= 0 && m.cursor < len(nets) {
				n := nets[m.cursor]
				attached := m.networkContainers(n)
				if len(attached) > 0 {
					idx := m.disconnectIdx % len(attached)
					if idx < 0 {
						idx = 0
					}
					prompt = fmt.Sprintf("Disconnect %s from %s?", attached[idx].Name, n.Name)
					if len(attached) > 1 {
						prompt += fmt.Sprintf(" (%d/%d, ←/→ switch)", idx+1, len(attached))
					}
				}
			}
		}
		confirmBtn := zone.Mark("act-confirm", s.StatusBadge(HealthError, " "+IconCheck+" [y/Enter] Confirm "))
		cancelBtn := zone.Mark("act-cancel", s.Key.Render("[ "+IconClose+" [n/Esc] Cancel ]"))
		body = s.Warn.Render(truncate(prompt, contentW)) + "\n\n" + confirmBtn + "  " + cancelBtn

	case len(specs) == 0:
		body = s.Muted.Render(m.tr().NoResource)

	default:
		curIdx := clampInt(m.actionCursor, 0, len(specs)-1)
		var lines []string
		var cur string
		curW := 0
		for i, sp := range specs {
			var styled string
			switch {
			case m.flashBtn == sp.id:
				styled = s.StatusBadge(HealthOK, " "+IconCheck+" "+strings.Trim(sp.label, "[] "))
			case m.focus == FocusMetadata && i == curIdx:
				health := HealthInfo
				if sp.destructive {
					health = HealthError
				}
				styled = s.StatusBadge(health, " "+strings.Trim(sp.label, "[] ")+" ")
			case sp.destructive:
				styled = s.Err.Render(sp.label)
			default:
				styled = s.Key.Render(sp.label)
			}
			btn := zone.Mark(sp.id, styled)
			bw := lipgloss.Width(styled)
			if cur == "" {
				cur = btn
				curW = bw
			} else if curW+2+bw <= contentW {
				cur += "  " + btn
				curW += 2 + bw
			} else {
				lines = append(lines, cur)
				cur = btn
				curW = bw
			}
		}
		if cur != "" {
			lines = append(lines, cur)
		}
		body = strings.Join(lines, "\n")
	}

	borderColor := ColorSecondary
	if m.focus == FocusMetadata {
		borderColor = ColorFocus
	}
	return renderBox(boxSpec{
		Width:       w,
		Height:      h,
		BorderColor: borderColor,
		TopTitle:    title,
		Body:        scrollLines(body, m.metaScroll, bodyRows),
		FootBadges:  []string{"Actions", fmt.Sprintf("%d", len(specs))},
	})
}

func actionTimeoutFor(id string) time.Duration {
	switch id {
	case "act-stop", "act-restart":
		return stopRestartTimeout
	case "act-pull-img":
		return pullImageTimeout
	default:
		return defaultActionTimeout
	}
}

func (m Model) triggerAction(id string) (tea.Model, tea.Cmd) {
	switch id {
	case "act-inspect":
		m.tab = TabDetails
		m.mainScroll = 0
		m.focus = FocusMain
		return m, nil
	case "act-whatsup":
		return m.dispatch(Command{Kind: CmdWhatsup, Name: "whatsup"})
	}

	if m.readOnly {
		err := fmt.Errorf("read-only mode enabled")
		m.status = IconClose + " " + err.Error()
		m.toast = m.status
		return m, func() tea.Msg {
			return dockerActionMsg{btnID: id, err: err}
		}
	}

	if id == "act-shell" {
		c, ok := m.selectedContainer()
		if !ok {
			return m, nil
		}
		if _, err := exec.LookPath("docker"); err != nil {
			return m, func() tea.Msg {
				return dockerActionMsg{btnID: id, err: fmt.Errorf("docker CLI not found in PATH")}
			}
		}
		args := []string{}
		if m.dockerHost != "" {
			args = append(args, "-H", m.dockerHost)
		}
		args = append(args, "exec", "-it", c.ID, "/bin/sh", "-c", "if command -v bash >/dev/null 2>&1; then exec bash; else exec /bin/sh; fi")
		cmd := exec.Command("docker", args...)
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
			return dockerActionMsg{label: "shell exited", btnID: "act-shell", err: err}
		})
	}

	act, ok := m.api.(ActionAPI)
	if !ok || m.api == nil {
		return m, func() tea.Msg {
			return dockerActionMsg{btnID: id, err: fmt.Errorf("docker actions unavailable")}
		}
	}

	timeout := actionTimeoutFor(id)
	switch id {
	case "act-start", "act-stop", "act-restart", "act-pause", "act-unpause", "act-rm":
		c, ok := m.selectedContainer()
		if !ok {
			return m, nil
		}
		force := c.State == "running" || c.State == "paused"
		return m, runDockerAction(m.ctx, id, timeout, func(ctx context.Context) (string, error) {
			switch id {
			case "act-start":
				return "Started " + c.Name, act.StartContainer(ctx, c.ID)
			case "act-stop":
				return "Stopped " + c.Name, act.StopContainer(ctx, c.ID)
			case "act-restart":
				return "Restarted " + c.Name, act.RestartContainer(ctx, c.ID)
			case "act-pause":
				return "Paused " + c.Name, act.PauseContainer(ctx, c.ID)
			case "act-unpause":
				return "Unpaused " + c.Name, act.UnpauseContainer(ctx, c.ID)
			default:
				return "Removed " + c.Name, act.RemoveContainer(ctx, c.ID, force)
			}
		})

	case "act-kill":
		c, ok := m.selectedContainer()
		if !ok {
			return m, nil
		}
		ext, ok := m.api.(ExtraActionAPI)
		if !ok {
			return m, func() tea.Msg {
				return dockerActionMsg{btnID: id, err: fmt.Errorf("kill action unavailable")}
			}
		}
		return m, runDockerAction(m.ctx, id, timeout, func(ctx context.Context) (string, error) {
			return "Killed " + c.Name, ext.KillContainer(ctx, c.ID)
		})

	case "act-disconnect":
		nets := m.filteredNetworks()
		if m.cursor < 0 || m.cursor >= len(nets) {
			return m, nil
		}
		n := nets[m.cursor]
		attached := m.networkContainers(n)
		if len(attached) == 0 {
			return m, func() tea.Msg {
				return dockerActionMsg{btnID: id, err: fmt.Errorf("no containers on %s", n.Name)}
			}
		}
		idx := m.disconnectIdx % len(attached)
		if idx < 0 {
			idx = 0
		}
		target := attached[idx]
		return m, runDockerAction(m.ctx, id, timeout, func(ctx context.Context) (string, error) {
			return "Disconnected " + target.Name, act.DisconnectNetwork(ctx, n.ID, target.ID)
		})

	case "act-prune-net":
		return m, runDockerAction(m.ctx, id, timeout, func(ctx context.Context) (string, error) {
			return "Pruned unused networks", act.PruneNetworks(ctx)
		})

	case "act-remove-vol":
		vols := m.filteredVolumes()
		if m.cursor < 0 || m.cursor >= len(vols) {
			return m, nil
		}
		v := vols[m.cursor]
		return m, runDockerAction(m.ctx, id, timeout, func(ctx context.Context) (string, error) {
			return "Removed " + v.Name, act.RemoveVolume(ctx, v.Name)
		})

	case "act-prune-vol":
		ext, ok := m.api.(ExtraActionAPI)
		if !ok {
			return m, func() tea.Msg {
				return dockerActionMsg{btnID: id, err: fmt.Errorf("volume prune unavailable")}
			}
		}
		return m, runDockerAction(m.ctx, id, timeout, func(ctx context.Context) (string, error) {
			reclaimed, err := ext.PruneVolumes(ctx)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Pruned volumes (%s)", humanBytes(reclaimed)), nil
		})

	case "act-pull-img":
		imgs := m.filteredImages()
		if m.cursor < 0 || m.cursor >= len(imgs) {
			return m, nil
		}
		img := imgs[m.cursor]
		ref := img.DisplayName()
		if ref == img.ShortID() {
			return m, func() tea.Msg {
				return dockerActionMsg{btnID: id, err: fmt.Errorf("untagged image")}
			}
		}
		m.status = "pulling " + ref + "…"
		return m, runDockerAction(m.ctx, id, timeout, func(ctx context.Context) (string, error) {
			return "Pulled " + ref, act.PullImage(ctx, ref)
		})

	case "act-remove-img":
		imgs := m.filteredImages()
		if m.cursor < 0 || m.cursor >= len(imgs) {
			return m, nil
		}
		img := imgs[m.cursor]
		return m, runDockerAction(m.ctx, id, timeout, func(ctx context.Context) (string, error) {
			return "Removed " + img.DisplayName(), act.RemoveImage(ctx, img.ID)
		})

	case "act-prune-img":
		ext, ok := m.api.(ExtraActionAPI)
		if !ok {
			return m, func() tea.Msg {
				return dockerActionMsg{btnID: id, err: fmt.Errorf("image prune unavailable")}
			}
		}
		return m, runDockerAction(m.ctx, id, timeout, func(ctx context.Context) (string, error) {
			reclaimed, err := ext.PruneImages(ctx)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Pruned images (%s)", humanBytes(reclaimed)), nil
		})
	}
	return m, nil
}

func runDockerAction(parent context.Context, btnID string, timeout time.Duration, fn func(context.Context) (string, error)) tea.Cmd {
	if parent == nil {
		parent = context.Background()
	}
	if timeout <= 0 {
		timeout = defaultActionTimeout
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		label, err := fn(ctx)
		return dockerActionMsg{label: label, btnID: btnID, err: err}
	}
}
