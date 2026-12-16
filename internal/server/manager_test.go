package server

import (
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vehicle"
)

func waitState(t *testing.T, m *manager, want string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if st, _, _, _ := m.status(); st == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	st, e, _, _ := m.status()
	t.Fatalf("state %s (%s), want %s", st, e, want)
}

// Disconnecting while connecting really disconnects, and connecting
// again right away works.
func TestManagerDisconnectWhileConnecting(t *testing.T) {
	m := newManager(journal.New(100), nil)
	cfg := vehicle.Config{Adapter: vehicle.AdapterSim, Profile: vehicle.ProfileRuAuto, SimVariant: "gaz-mikas"}
	for i := 0; i < 5; i++ {
		m.connect(cfg, nil)
		time.Sleep(time.Duration(i*30) * time.Millisecond)
		m.disconnect()
		if st, _, _, _ := m.status(); st != StateIdle {
			t.Fatalf("round %d: state %s after disconnect", i, st)
		}
	}
	m.waitReleased(20 * time.Second)
	time.Sleep(200 * time.Millisecond)
	if m.session() != nil {
		t.Fatal("a cancelled attempt left a session behind")
	}
	m.connect(cfg, nil)
	m.connect(cfg, nil) // a second click replaces the first attempt
	waitState(t, m, StateConnected)
	if m.session() == nil {
		t.Fatal("connected without a session")
	}
	m.disconnect()
	m.waitReleased(20 * time.Second)
}
