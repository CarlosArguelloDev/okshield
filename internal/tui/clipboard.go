package tui

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"
	"github.com/mattn/go-isatty"
)

const (
	toastDuration = 1500 * time.Millisecond
	maxOSC52Bytes = 75000
)

type clipboardCopiedMsg struct {
	label string
	btnID string
	err   error
}

type clipboardClearMsg struct {
	seq int
}

type copyTarget struct {
	key   string
	label string
	value string
}

func formatOSC52(text string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07"
}

func formatOSC52ForEnv(text string, inTmux, inScreen bool) string {
	osc := formatOSC52(text)
	switch {
	case inTmux:
		return "\x1bPtmux;" + strings.ReplaceAll(osc, "\x1b", "\x1b\x1b") + "\x1b\\"
	case inScreen:
		return "\x1bP" + osc + "\x1b\\"
	default:
		return osc
	}
}

func writeOSC52(text string) bool {
	if len(text) > maxOSC52Bytes {
		return false
	}
	inTmux := os.Getenv("TMUX") != ""
	inScreen := strings.HasPrefix(os.Getenv("TERM"), "screen") && !inTmux
	seq := formatOSC52ForEnv(text, inTmux, inScreen)

	if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
		_, werr := tty.WriteString(seq)
		_ = tty.Close()
		if werr == nil {
			return true
		}
	}
	if isatty.IsTerminal(os.Stderr.Fd()) || isatty.IsCygwinTerminal(os.Stderr.Fd()) {
		_, werr := os.Stderr.WriteString(seq)
		return werr == nil
	}
	return false
}

func copyToClipboard(text, label, btnID string) tea.Cmd {
	if text == "" {
		return nil
	}
	return func() tea.Msg {
		oscOK := writeOSC52(text)
		err := clipboard.WriteAll(text)
		if err != nil && !oscOK {
			return clipboardCopiedMsg{label: label, btnID: btnID, err: err}
		}
		return clipboardCopiedMsg{label: label, btnID: btnID}
	}
}

func (m Model) copyIcon(key string) string {
	zoneID := "copy-meta-" + key
	if m.flashBtn == zoneID {
		return zone.Mark(zoneID, m.styles.OK.Render("\u00a0"+IconCheck+"\u00a0\u00a0"))
	}
	return zone.Mark(zoneID, m.styles.Key.Render("\u00a0"+IconCopy+"\u00a0\u00a0"))
}

func (m Model) metaCopyTargets() []copyTarget {
	switch m.view {
	case ViewNetworks:
		nets := m.filteredNetworks()
		if m.cursor < 0 || m.cursor >= len(nets) {
			return nil
		}
		n := nets[m.cursor]
		targets := []copyTarget{
			{key: "d-net-name", label: n.Name, value: n.Name},
		}
		for i, sn := range n.Subnets {
			targets = append(targets, copyTarget{
				key:   fmt.Sprintf("d-subnet-%d", i),
				label: sn.CIDR,
				value: sn.CIDR,
			})
		}
		return targets

	case ViewVolumes:
		vols := m.filteredVolumes()
		if m.cursor < 0 || m.cursor >= len(vols) {
			return nil
		}
		v := vols[m.cursor]
		return []copyTarget{
			{key: "d-vol-name", label: v.Name, value: v.Name},
			{key: "d-vol-mp", label: v.Mountpoint, value: v.Mountpoint},
		}

	case ViewImages:
		imgs := m.filteredImages()
		if m.cursor < 0 || m.cursor >= len(imgs) {
			return nil
		}
		img := imgs[m.cursor]
		return []copyTarget{
			{key: "d-img-tag", label: img.DisplayName(), value: img.DisplayName()},
			{key: "d-img-id", label: img.ShortID(), value: img.ID},
		}

	default:
		c, ok := m.selectedContainer()
		if !ok {
			return nil
		}
		targets := []copyTarget{
			{key: "d-name", label: c.Name, value: c.Name},
			{key: "d-id-short", label: c.ShortID(), value: c.ShortID()},
			{key: "d-id-full", label: c.ShortID(), value: c.ID},
			{key: "d-image", label: c.Image, value: c.Image},
		}
		if m.detail.ID == c.ID && len(m.detail.Cmd) > 0 {
			targets = append(targets, copyTarget{
				key:   "d-cmd",
				label: "cmd",
				value: strings.Join(m.detail.Cmd, " "),
			})
		}
		for i, p := range c.Ports {
			val := fmt.Sprintf("%d/%s", p.Private, p.Proto)
			if p.Public != 0 {
				val = fmt.Sprintf("%s:%d->%d/%s", orDash(p.IP), p.Public, p.Private, p.Proto)
			}
			targets = append(targets, copyTarget{
				key:   fmt.Sprintf("d-port-%d", i),
				label: val,
				value: val,
			})
		}
		for i, n := range c.Networks {
			targets = append(targets, copyTarget{
				key:   fmt.Sprintf("d-ip-%d", i),
				label: n.IP,
				value: n.IP,
			})
		}
		for i, mt := range c.Mounts {
			targets = append(targets, copyTarget{
				key:   fmt.Sprintf("d-mount-%d", i),
				label: mt.Destination,
				value: mt.Destination,
			})
		}
		return targets
	}
}
