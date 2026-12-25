package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"git.yomimasu.net/lvr/keylight/internal/light"
)

func (m *Model) tooSmall() bool {
	return m.width < 34 || m.height < 9
}

// View renders confirmed and pending state within the current terminal size.
func (m *Model) View() tea.View {
	var lines []string
	switch {
	case m.tooSmall():
		lines = []string{"Resize terminal", "q: quit"}
	default:
		status := "Ready"
		switch {
		case m.active == writing:
			status = "Applying changes..."
		case m.active == recovering:
			status = "Unknown: reconciling..."
		case m.active == reading && !m.fresh && m.haveState:
			status = "Reading (stale values)"
		case m.active == reading:
			status = "Reading..."
		case !m.fresh && m.haveState:
			status = "Stale: last known values"
		case !m.fresh:
			status = "Unknown"
		case m.windowOpen && m.queued != (light.Patch{}):
			status = "Changes pending"
		}
		lines = []string{"KEYLIGHT  |  " + status}
		compactHelp := m.help && m.height < 12
		if !compactHelp {
			lines = append(lines, "Target: "+m.target, "")
		}
		power, brightness, temp := "--", "--", "--"
		if m.haveState {
			power = powerLabel(m.confirmed.On)
			brightness = brightnessLabel(m.confirmed.Brightness)
			temp = temperatureLabel(m.confirmed.Mired)
			want := m.desired()
			if m.confirmed.On != want.On {
				power += " -> " + powerLabel(want.On)
			}
			if m.confirmed.Brightness != want.Brightness {
				brightness += " -> " + brightnessLabel(want.Brightness)
			}
			if m.confirmed.Mired != want.Mired {
				temp += " -> " + temperatureLabel(want.Mired)
			}
		}
		brightnessMark, tempMark := "> ", "  "
		if m.temperatureSelected {
			brightnessMark, tempMark = tempMark, brightnessMark
		}
		lines = append(lines, "  Power: "+power, brightnessMark+"Brightness: "+brightness, tempMark+"Temperature: "+temp)
		footer := []string{"r refresh   ? help   q quit"}
		if m.help {
			footer[0] = "r refresh   ? help   q/Ctrl-C quit"
			footer = append(footer, "Space toggles power", "Up/down or k/j selects", "Left/right or h/l adjusts")
		}
		if !compactHelp {
			footer = append([]string{""}, footer...)
		}
		if m.notice != "" {
			lines = append(lines, m.noticeLines(min(4, m.height-len(lines)-len(footer)))...)
		}
		lines = append(lines, footer...)
		if m.height > len(lines) && m.help {
			lines = append(lines, "Pending values follow ->.")
		} else if m.height > len(lines) {
			lines = append(lines, "Space power   Arrows adjust")
		}
	}
	lines = lines[:min(len(lines), max(0, m.height))]
	for i := range lines {
		lines[i] = crop(lines[i], m.width)
	}
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}

func (m *Model) noticeLines(rows int) []string {
	text := ascii(m.notice)
	lines := wrap(text, m.width, rows+1)
	if len(lines) <= rows {
		return lines
	}
	var summary string
	switch {
	case m.active == recovering:
		summary = "Checking light. Edits discarded."
	case !m.fresh:
		summary = "Check host/network. r to retry."
	default:
		summary = "Check the reported settings."
	}
	return append([]string{summary}, wrap(text, m.width, rows-1)...)
}

func powerLabel(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func brightnessLabel(value int) string {
	return fmt.Sprintf("%d%%", value)
}

func temperatureLabel(mired int) string {
	return fmt.Sprintf("%d K", light.Kelvin(mired))
}

func ascii(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '–':
			return '-'
		case r < ' ' || r > '~':
			return '?'
		default:
			return r
		}
	}, s)
}

func crop(line string, width int) string {
	width = max(0, width)
	if len(line) <= width {
		return line
	}
	if width < 4 {
		return line[:width]
	}
	return line[:width-3] + "..."
}

func wrap(s string, width, rows int) []string {
	var lines []string
	for len(s) > width && len(lines)+1 < rows {
		at := strings.LastIndexByte(s[:width+1], ' ')
		if at < 1 {
			at = width
		}
		lines = append(lines, s[:at])
		s = strings.TrimLeft(s[at:], " ")
	}
	if rows > 0 {
		lines = append(lines, crop(s, width))
	}
	return lines
}
