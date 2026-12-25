// Package tui provides a Bubble Tea interface for controlling one Key Light.
// It serialises device operations and keeps confirmed state separate from edits.
package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"git.yomimasu.net/lvr/keylight/internal/light"
)

const editWindow = 120 * time.Millisecond

type device interface {
	Read(context.Context) (light.State, error)
	Write(context.Context, light.Patch) (light.State, error)
}

type operation uint8

const (
	idle operation = iota
	reading
	writing
	recovering
)

type result struct {
	id    uint64
	state light.State
	err   error
}

type editWindowElapsed struct{}

// Model is the terminal interface state. Use New to construct a Model.
// Its methods must be called serially by the Bubble Tea event loop; returned
// commands perform device I/O without modifying the model.
type Model struct {
	ctx    context.Context
	cancel context.CancelFunc
	device device
	target string

	confirmed     light.State
	haveState     bool
	fresh         bool
	queued        light.Patch
	inFlight      light.Patch
	active        operation
	requestID     uint64
	windowOpen    bool
	refreshQueued bool
	notice        string
	quitting      bool

	temperatureSelected bool
	help                bool
	width, height       int
}

// New creates a model that reads and writes d using ctx. The device must return
// complete, validated states. The target is a display label, not an address to
// dial. The caller must supply a non-nil cancel function that cancels ctx;
// the model calls it on quit to cancel in-flight work and discard queued edits.
func New(ctx context.Context, cancel context.CancelFunc, d device, target string) *Model {
	return &Model{ctx: ctx, cancel: cancel, device: d, target: target, width: 80, height: 24}
}

// Init schedules the initial device read.
func (m *Model) Init() tea.Cmd {
	return m.start(reading)
}

// Update handles terminal events and command results, scheduling device work
// without performing network I/O in the event loop.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.quitting || m.ctx.Err() != nil {
		return m, nil
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case editWindowElapsed:
		if m.windowOpen {
			m.windowOpen = false
			if m.queued != (light.Patch{}) {
				m.inFlight, m.queued = m.queued, light.Patch{}
				m.notice = ""
				return m, m.start(writing)
			}
			return m, m.next()
		}
	case result:
		if m.active != idle && msg.id == m.requestID {
			return m, m.finish(msg)
		}
	}
	return m, nil
}

func (m *Model) key(key tea.KeyPressMsg) tea.Cmd {
	switch key.String() {
	case "q", "ctrl+c":
		m.quitting = true
		m.cancel()
		return tea.Quit
	case "?":
		m.help = !m.help
	case "up", "k":
		m.temperatureSelected = false
	case "down", "j":
		m.temperatureSelected = true
	case "r":
		if m.active != reading && m.active != recovering {
			m.refreshQueued = true
			return m.next()
		}
	case "left", "h":
		return m.adjust(-1)
	case "right", "l":
		return m.adjust(1)
	default:
		if key.Code == tea.KeySpace && key.Mod == 0 && m.canAdjust() {
			on := !m.desired().On
			m.queued.On = &on
			return m.next()
		}
	}
	return nil
}

func (m *Model) canAdjust() bool {
	return !m.tooSmall() && m.fresh && (m.active == idle || m.active == writing)
}

func (m *Model) desired() light.State {
	return m.queued.Apply(m.inFlight.Apply(m.confirmed))
}

func (m *Model) adjust(direction int) tea.Cmd {
	if !m.canAdjust() {
		return nil
	}
	current := m.desired()
	if m.temperatureSelected {
		value := light.Mired(light.Kelvin(current.Mired) + direction*100)
		if value != current.Mired {
			m.queued.Mired = &value
		}
	} else {
		value := min(max(current.Brightness+direction*5, 0), 100)
		if value != current.Brightness {
			m.queued.Brightness = &value
		}
	}
	return m.next()
}

func (m *Model) next() tea.Cmd {
	if m.active != idle {
		return nil
	}
	m.queued = m.queued.ChangesFrom(m.confirmed)
	if m.windowOpen {
		return nil
	}
	if m.queued != (light.Patch{}) {
		m.windowOpen = true
		ctx := m.ctx
		return func() tea.Msg {
			timer := time.NewTimer(editWindow)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return nil
			case <-timer.C:
				return editWindowElapsed{}
			}
		}
	}
	if m.refreshQueued {
		m.refreshQueued = false
		m.notice = ""
		return m.start(reading)
	}
	return nil
}

func (m *Model) start(op operation) tea.Cmd {
	m.active = op
	m.requestID++
	ctx, d, id, patch := m.ctx, m.device, m.requestID, m.inFlight
	return func() tea.Msg {
		if err := ctx.Err(); err != nil {
			return result{id: id, err: err}
		}
		var s light.State
		var err error
		if op == writing {
			s, err = d.Write(ctx, patch)
		} else {
			s, err = d.Read(ctx)
		}
		return result{id: id, state: s, err: err}
	}
}

func (m *Model) finish(msg result) tea.Cmd {
	op, sent := m.active, m.inFlight
	m.active, m.inFlight = idle, light.Patch{}
	if msg.err != nil {
		m.fresh = false
		switch op {
		case writing:
			m.notice = fmt.Sprintf("Write not confirmed: %v. Pending edits discarded.", msg.err)
			m.queued, m.refreshQueued = light.Patch{}, false
			if errors.Is(msg.err, light.ErrConfirmationFailed) {
				m.notice += " Press r to retry."
				return nil
			}
			return m.start(recovering)
		case recovering:
			m.notice += fmt.Sprintf(" Refresh failed: %v. Press r to retry.", msg.err)
		default:
			m.notice = fmt.Sprintf("Refresh failed: %v. Check the address and connection, then press r.", msg.err)
		}
		return nil
	}

	m.confirmed, m.haveState, m.fresh = msg.state, true, true
	switch {
	case op == recovering:
		m.notice += " State refreshed; check it before adjusting."
	case op == writing && sent.ChangesFrom(msg.state) != (light.Patch{}):
		m.notice = "Light returned a different setting. Showing the reported state."
	}
	return m.next()
}
