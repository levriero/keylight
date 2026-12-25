package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"git.yomimasu.net/lvr/keylight/internal/light"
)

type fakeDevice struct {
	state             light.State
	reads             int
	patches           []light.Patch
	readErr, writeErr error
	write             func(context.Context) (light.State, error)
}

func (d *fakeDevice) Read(context.Context) (light.State, error) {
	d.reads++
	return d.state, d.readErr
}

func (d *fakeDevice) Write(ctx context.Context, patch light.Patch) (light.State, error) {
	d.patches = append(d.patches, patch)
	if d.write != nil {
		return d.write(ctx)
	}
	d.state = patch.Apply(d.state)
	return d.state, d.writeErr
}

func newTestModel(t *testing.T) (*Model, *fakeDevice) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	d := &fakeDevice{state: light.State{Brightness: 20, Mired: 230}}
	return New(ctx, cancel, d, "light.example:9123"), d
}

func press(m *Model, code rune) tea.Cmd {
	return update(m, tea.KeyPressMsg{Code: code})
}

func update(m *Model, msg tea.Msg) tea.Cmd {
	_, cmd := m.Update(msg)
	return cmd
}

func deliver(t *testing.T, m *Model, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command")
	}
	return update(m, cmd())
}

func hasView(t *testing.T, m *Model, parts ...string) {
	t.Helper()
	view := m.View().Content
	unwrapped := strings.Join(strings.Fields(view), " ")
	for _, part := range parts {
		if !strings.Contains(unwrapped, part) {
			t.Errorf("view missing %q:\n%s", part, view)
		}
	}
}

func TestOffStateEdits(t *testing.T) {
	m, d := newTestModel(t)
	initial := m.Init()
	if press(m, 'l') != nil || press(m, tea.KeySpace) != nil {
		t.Fatal("adjustment accepted before initial read")
	}
	deliver(t, m, initial)
	hasView(t, m, "Ready", "Power: off", "Brightness: 20%", "4348 K", "light.example:9123")
	if d.reads != 1 || len(d.patches) != 0 {
		t.Fatalf("startup did not exclusively read: %+v", d)
	}
	press(m, tea.KeyDown)
	timer := press(m, tea.KeyRight)
	hasView(t, m, "Changes pending", "> Temperature: 4348 K -> 4444 K", "Power: off")
	write := deliver(t, m, timer)
	if len(d.patches) != 0 {
		t.Fatal("update executed I/O synchronously")
	}
	hasView(t, m, "Applying changes...", "4348 K -> 4444 K")
	deliver(t, m, write)
	hasView(t, m, "Ready", "4444 K", "Power: off")
	if len(d.patches) != 1 || d.patches[0].On != nil || d.patches[0].Brightness != nil || d.state.On {
		t.Fatalf("expected temperature-only write: %+v", d)
	}
}

func TestRapidEditsAndRefreshAreSerial(t *testing.T) {
	m, d := newTestModel(t)
	deliver(t, m, m.Init())
	if press(m, 'l') == nil || press(m, 'l') != nil || press(m, 'l') != nil {
		t.Fatal("a burst should schedule one edit window")
	}
	first := update(m, editWindowElapsed{})
	if first == nil {
		t.Fatal("edit window did not schedule first write")
	}
	for range 5 {
		if press(m, 'l') != nil {
			t.Fatal("started overlapping work")
		}
	}
	if press(m, 'r') != nil {
		t.Fatal("refresh overlapped a write")
	}
	hasView(t, m, "20% -> 60%")
	firstResult := first()
	if d.state.Brightness != 35 || len(d.patches) != 1 || d.reads != 1 {
		t.Fatalf("first burst not coalesced: %+v", d)
	}
	if update(m, firstResult) == nil {
		t.Fatal("final intention was not scheduled")
	}
	hasView(t, m, "35% -> 60%")
	second := update(m, editWindowElapsed{})
	if update(m, firstResult) != nil {
		t.Fatal("late response scheduled more work")
	}
	hasView(t, m, "35% -> 60%")
	refresh := deliver(t, m, second)
	if d.state.Brightness != 60 || len(d.patches) != 2 || d.reads != 1 {
		t.Fatalf("final intention not applied before refresh: %+v", d)
	}
	deliver(t, m, refresh)
	hasView(t, m, "Ready", "60%")
	if d.reads != 2 || len(d.patches) != 2 {
		t.Fatalf("refresh was not exclusively a read: %+v", d)
	}
}

func TestPowerIntentAndDeviceReportedState(t *testing.T) {
	m, d := newTestModel(t)
	deliver(t, m, m.Init())
	press(m, tea.KeySpace)
	press(m, tea.KeySpace)
	if update(m, editWindowElapsed{}) != nil {
		t.Fatal("two toggles in one window should cancel each other")
	}
	if press(m, tea.KeySpace) == nil {
		t.Fatal("toggle did not schedule work")
	}
	first := update(m, editWindowElapsed{})
	press(m, tea.KeySpace)
	hasView(t, m, "Applying changes...")
	if deliver(t, m, first) == nil {
		t.Fatal("toggle during write lost")
	}
	hasView(t, m, "Power: on -> off")
	if !d.state.On || d.patches[0].Brightness != nil || d.patches[0].Mired != nil {
		t.Fatal("first toggle did not send just power on")
	}
	deliver(t, m, update(m, editWindowElapsed{}))
	hasView(t, m, "Power: off")
	if d.state.On || len(d.patches) != 2 {
		t.Fatal("second toggle did not turn power off")
	}

	d.write = func(context.Context) (light.State, error) {
		return light.State{Brightness: 24, Mired: 230}, nil
	}
	press(m, 'l')
	if deliver(t, m, update(m, editWindowElapsed{})) != nil {
		t.Fatal("device-reported difference should not cause an automatic retry")
	}
	hasView(t, m, "Brightness: 24%", "different setting")
}

func TestTimeoutReconcilesWithoutReplaying(t *testing.T) {
	m, d := newTestModel(t)
	deliver(t, m, m.Init())
	d.writeErr = context.DeadlineExceeded
	press(m, tea.KeySpace)
	write := update(m, editWindowElapsed{})
	press(m, 'l')
	reconcile := deliver(t, m, write)
	hasView(t, m, "Unknown: reconciling", "Write not confirmed", "Pending edits discarded")
	if press(m, tea.KeySpace) != nil || press(m, 'l') != nil {
		t.Fatal("adjustment accepted after an uncertain write")
	}
	if deliver(t, m, reconcile) != nil {
		t.Fatal("unexpected retry after reconciliation")
	}
	hasView(t, m, "Ready", "Power: on", "Brightness: 20%", "State refreshed")
	if d.reads != 2 || len(d.patches) != 1 {
		t.Fatalf("expected one reconciliation read, no replay: %+v", d)
	}
}

func TestFailedWriteReadback(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		reads int
	}{
		{"timeout then failed refresh", context.DeadlineExceeded, 2},
		{"failed confirmation inside write", fmt.Errorf("%w: offline", light.ErrConfirmationFailed), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, d := newTestModel(t)
			deliver(t, m, m.Init())
			d.writeErr, d.readErr = tc.err, errors.New("offline")
			press(m, tea.KeySpace)
			write := update(m, editWindowElapsed{})
			press(m, 'l')
			press(m, 'r')
			next := deliver(t, m, write)
			if tc.reads == 2 {
				next = deliver(t, m, next)
			}
			if next != nil || d.reads != tc.reads {
				t.Fatal("unexpected automatic retry")
			}
			hasView(t, m, "Stale", "Pending edits discarded", "Press r")
			if press(m, 'l') != nil || press(m, tea.KeySpace) != nil {
				t.Fatal("accepted edits while stale")
			}
			d.readErr = nil
			if deliver(t, m, press(m, 'r')) != nil || len(d.patches) != 1 {
				t.Fatal("replayed pending work after refresh")
			}
			hasView(t, m, "Ready", "Power: on", "Brightness: 20%")
			if press(m, 'l') == nil {
				t.Fatal("edits still blocked after refresh")
			}
		})
	}
}

func TestReadFailureAndRecovery(t *testing.T) {
	m, d := newTestModel(t)
	d.readErr = errors.New("connection refused")
	deliver(t, m, m.Init())
	hasView(t, m, "Unknown", "Power: --", "connection refused", "press r")
	d.readErr = nil
	deliver(t, m, press(m, 'r'))
	hasView(t, m, "Ready", "20%")
	d.readErr = errors.New("unreachable")
	deliver(t, m, press(m, 'r'))
	hasView(t, m, "Stale", "20%", "unreachable")
	for _, code := range []rune{'l', 'h', tea.KeySpace} {
		if press(m, code) != nil {
			t.Fatalf("accepted adjustment %q on stale state", code)
		}
	}
	if len(d.patches) != 0 {
		t.Fatal("reads should not mutate the light")
	}
}

func TestQuitCancelsInFlightWork(t *testing.T) {
	m, d := newTestModel(t)
	started := make(chan struct{})
	d.write = func(ctx context.Context) (light.State, error) {
		close(started)
		<-ctx.Done()
		return light.State{}, ctx.Err()
	}
	deliver(t, m, m.Init())
	press(m, 'l')
	write := update(m, editWindowElapsed{})
	done := make(chan tea.Msg, 1)
	go func() { done <- write() }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("write did not start")
	}
	press(m, 'l')
	quit := update(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if quit == nil {
		t.Fatal("Ctrl-C did not quit")
	}
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatal("expected a quit message")
	}
	select {
	case late := <-done:
		if !errors.Is(late.(result).err, context.Canceled) || update(m, late) != nil {
			t.Fatal("in-flight write was not cancelled or scheduled extra work")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write did not observe cancellation")
	}
	if d.reads != 1 || len(d.patches) != 1 {
		t.Fatalf("quit triggered additional I/O: %+v", d)
	}
}

func TestQuitBeforeScheduledWriteStarts(t *testing.T) {
	m, d := newTestModel(t)
	deliver(t, m, m.Init())
	press(m, 'l')
	write := update(m, editWindowElapsed{})
	press(m, 'q')
	deliver(t, m, write)
	if len(d.patches) != 0 {
		t.Fatal("a scheduled command started a write after quitting")
	}
}

func TestCompactRefreshFailure(t *testing.T) {
	m, d := newTestModel(t)
	update(m, tea.WindowSizeMsg{Width: 34, Height: 9})
	d.readErr = errors.New("connection refused")
	deliver(t, m, m.Init())
	hasView(t, m, "Unknown", "Check host/network. r to retry.")
	press(m, '?')
	hasView(t, m, "r to retry", "r refresh", "? help", "q/Ctrl-C quit", "Space toggles power",
		"Up/down or k/j selects", "Left/right or h/l adjusts")
	press(m, '?')
	hasView(t, m, "Target:", "r to retry")
}

func TestCompactRecoveryNotice(t *testing.T) {
	for _, failed := range []bool{false, true} {
		m, d := newTestModel(t)
		deliver(t, m, m.Init())
		update(m, tea.WindowSizeMsg{Width: 34, Height: 9})
		d.writeErr = context.DeadlineExceeded
		press(m, tea.KeySpace)
		read := deliver(t, m, update(m, editWindowElapsed{}))
		hasView(t, m, "Edits discarded")
		if failed {
			d.readErr = errors.New("offline")
		}
		deliver(t, m, read)
		if failed {
			hasView(t, m, "Stale", "r to retry")
		} else {
			hasView(t, m, "Ready", "Check the reported settings")
		}
	}
}

func TestHelpAndResize(t *testing.T) {
	m, d := newTestModel(t)
	d.readErr = fmt.Errorf("server said %s", "\x1b[31m")
	deliver(t, m, m.Init())
	press(m, '?')
	hasView(t, m, "Space toggles power", "Left/right or h/l")
	if strings.ContainsRune(m.View().Content, '\x1b') {
		t.Fatal("device error escaped into terminal output")
	}
	for _, size := range []tea.WindowSizeMsg{
		{Width: 36, Height: 9},
		{Width: 20, Height: 3},
		{Width: 3, Height: 1},
		{Width: 0, Height: 0},
	} {
		update(m, size)
		view := m.View().Content
		if view == "" && size.Height == 0 {
			continue
		}
		lines := strings.Split(view, "\n")
		if len(lines) > size.Height {
			t.Errorf("too many rows at %+v: %q", size, view)
		}
		for _, line := range lines {
			if len(line) > size.Width {
				t.Errorf("line overflows at %+v: %q", size, line)
			}
		}
	}
	d.readErr = nil
	deliver(t, m, press(m, 'r'))
	update(m, tea.WindowSizeMsg{Width: 20, Height: 3})
	hasView(t, m, "Resize terminal", "q: quit")
	if press(m, tea.KeySpace) != nil || press(m, 'l') != nil {
		t.Fatal("accepted edits when controls were not visible")
	}
	if press(m, 'q') == nil {
		t.Fatal("cannot quit at small terminal size")
	}
}
