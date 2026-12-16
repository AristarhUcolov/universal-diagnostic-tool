package vehicle

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestScan: the system scan of the simulated CAN car finds the engine
// (UDS), the gearbox (OBD only), the ABS and the airbag; the ABS code is
// read with its description; a second scan adds nothing.
func TestScan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := Connect(ctx, Config{Adapter: AdapterSim, Profile: ProfileOBD, SimVariant: "can"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before := len(s.ECUs())
	calls := 0
	units, err := s.Scan(ctx, func(done, total int) {
		calls++
		if done > total {
			t.Errorf("progress %d of %d", done, total)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls == 0 {
		t.Error("no progress reported")
	}
	got := map[string]ScanUnit{}
	for _, u := range units {
		got[u.Tx] = u
	}
	want := map[string]struct{ proto, name string }{
		"7E0": {"uds", "SIM ENGINE 1.6"},
		"7E1": {"", ""}, // answers OBD only
		"7B0": {"uds", "ABS-ESP SIM8"},
		"780": {"uds", "SRS-AIRBAG SIM2"},
	}
	if len(units) != len(want) {
		t.Errorf("found %d units, want %d: %+v", len(units), len(want), units)
	}
	for tx, w := range want {
		u, ok := got[tx]
		if !ok {
			t.Errorf("unit %s not found", tx)
			continue
		}
		if u.Proto != w.proto || u.Name != w.name || u.New != (w.proto != "") {
			t.Errorf("unit %s: %+v, want %s %q", tx, u, w.proto, w.name)
		}
	}
	if n := len(s.ECUs()); n != before+3 {
		t.Fatalf("%d control units after the scan, want %d", n, before+3)
	}

	abs, err := s.ECU(got["7B0"].ECU)
	if err != nil {
		t.Fatal(err)
	}
	if abs.Desc.Role.Get("en") == "" || abs.Desc.Notes.Get("ru") == "" {
		t.Errorf("ABS unit without role or notes: %+v", abs.Desc)
	}
	codes, err := abs.Handler().ReadDTC(ctx)
	if err != nil || len(codes) != 1 || codes[0].Code != "C0031" || codes[0].Desc.Get("en") == "" {
		t.Fatalf("ABS codes: %+v %v", codes, err)
	}
	if err := abs.Handler().ClearDTC(ctx); err != nil {
		t.Fatal(err)
	}
	if n := s.World().Units["abs"].Codes(); n != 0 {
		t.Errorf("%d ABS codes after clearing", n)
	}

	again, err := s.Scan(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range again {
		if u.New {
			t.Errorf("second scan added %s again", u.Tx)
		}
	}
	if n := len(s.ECUs()); n != before+3 {
		t.Errorf("%d control units after the second scan", n)
	}
}

// TestScanRefused: the CAN monitor only listens, and K-Line has no scan.
func TestScanRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, c := range []struct {
		cfg  Config
		want error
	}{
		{Config{Adapter: AdapterSim, Profile: ProfileMonitor, SimVariant: "can"}, ErrScanMonitor},
		{Config{Adapter: AdapterSim, Profile: ProfileOBD, SimVariant: "obd-kline"}, ErrScanNoCAN},
	} {
		s, err := Connect(ctx, c.cfg, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Scan(ctx, nil); !errors.Is(err, c.want) {
			t.Errorf("%s/%s: %v, want %v", c.cfg.Profile, c.cfg.SimVariant, err, c.want)
		}
		s.Close()
	}
}
