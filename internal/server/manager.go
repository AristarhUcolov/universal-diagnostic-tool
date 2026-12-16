package server

import (
	"context"
	"sync"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vehicle"
)

// Connection states.
const (
	StateIdle       = "idle"
	StateConnecting = "connecting"
	StateConnected  = "connected"
	StateError      = "error"
)

// releaseWait is how long a new connection waits for the previous one
// to let go of the adapter.
const releaseWait = 20 * time.Second

// manager owns the current vehicle session.
type manager struct {
	mu       sync.Mutex
	sess     *vehicle.Session
	state    string
	err      string
	errCode  string // see vehicle.ErrorCode
	progress []string
	cancel   context.CancelFunc
	// gen counts connections and disconnections: an attempt only takes
	// effect if nothing happened since it started.
	gen int
	// released is closed when the previous session or attempt has let
	// go of the adapter (port, CAN interface, driver).
	released chan struct{}
	log      *journal.Journal
	onChange func()
}

func newManager(log *journal.Journal, onChange func()) *manager {
	return &manager{state: StateIdle, log: log, onChange: onChange}
}

func (m *manager) session() *vehicle.Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sess
}

func (m *manager) changed() {
	if m.onChange != nil {
		m.onChange()
	}
}

// stopLocked ends the current session or attempt: the attempt is
// cancelled at once and the session closed in the background. It
// returns a channel closed when the adapter is free again. m.mu must be
// held.
func (m *manager) stopLocked() chan struct{} {
	m.gen++
	s, cancel, prev := m.sess, m.cancel, m.released
	m.sess, m.cancel = nil, nil
	if cancel != nil {
		cancel()
	}
	if s == nil {
		return prev
	}
	// Closing waits for requests in progress (on a K-Line a goodbye in
	// the middle of an exchange garbles both), which can take seconds;
	// the interface does not wait for it, the next connection does.
	free := make(chan struct{})
	go func() {
		defer close(free)
		s.Close()
	}()
	return free
}

// connect starts connecting in the background.
func (m *manager) connect(cfg vehicle.Config, done func(*vehicle.Session)) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	finished := make(chan struct{})
	m.mu.Lock()
	prev := m.stopLocked()
	gen := m.gen
	m.state, m.err, m.errCode, m.progress, m.cancel = StateConnecting, "", "", nil, cancel
	m.released = finished
	m.mu.Unlock()
	m.changed()
	go func() {
		defer close(finished)
		defer cancel()
		// The previous session may still hold the port. Wait even when
		// this attempt is cancelled meanwhile, so that the attempt after
		// it does not start too early either.
		if prev != nil {
			select {
			case <-prev:
			case <-time.After(releaseWait):
				journal.Warnf(m.log, "app", "the previous connection has not let go of the adapter; trying anyway")
			}
		}
		if ctx.Err() != nil {
			return
		}
		s, err := vehicle.Connect(ctx, cfg, m.log, func(step string) {
			m.mu.Lock()
			if m.gen == gen {
				m.progress = append(m.progress, step)
				if len(m.progress) > 50 {
					m.progress = m.progress[len(m.progress)-50:]
				}
			}
			m.mu.Unlock()
			m.changed()
		})
		m.mu.Lock()
		if m.gen != gen {
			// Disconnected or connecting elsewhere meanwhile.
			m.mu.Unlock()
			if s != nil {
				s.Close()
			}
			return
		}
		if err != nil {
			m.state, m.err, m.errCode = StateError, err.Error(), vehicle.ErrorCode(err)
		} else {
			m.state, m.sess = StateConnected, s
		}
		m.cancel = nil
		m.mu.Unlock()
		if s != nil && done != nil {
			done(s)
		}
		m.changed()
	}()
}

// disconnect closes the session or aborts a connection attempt. The
// session closes in the background; wait for it with waitReleased.
func (m *manager) disconnect() {
	m.mu.Lock()
	m.released = m.stopLocked()
	m.state, m.err, m.errCode = StateIdle, "", ""
	m.mu.Unlock()
	m.changed()
}

// waitReleased waits until the adapter is free (for the program's exit).
func (m *manager) waitReleased(timeout time.Duration) {
	m.mu.Lock()
	ch := m.released
	m.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-time.After(timeout):
	}
}

func (m *manager) status() (state, err, code string, progress []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, m.err, m.errCode, append([]string(nil), m.progress...)
}
