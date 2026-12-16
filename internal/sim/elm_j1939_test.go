package sim

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/can"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/elm327"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j1939"
)

// newELMTruck is the simulated truck with an ELM327 on its diagnostic
// connector.
func newELMTruck(t *testing.T) (*CANBus, *Engine, *elm327.Device) {
	t.Helper()
	bus := NewCANBus(250000)
	e := NewEngine()
	bus.AttachJ1939Engine(e)
	t.Cleanup(bus.Close)
	dev, err := elm327.Open(context.Background(), ELMPort(bus, e), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dev.Close() })
	return bus, e, dev
}

func TestELM327J1939(t *testing.T) {
	t.Parallel()
	_, e, dev := newELMTruck(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	eb, err := dev.OpenBus(ctx, elm327.BusConfig{J1939: true})
	if err != nil {
		t.Fatal(err)
	}
	if !eb.Requests() || eb.Protocol() != "A" {
		t.Fatalf("requests %v, protocol %s", eb.Requests(), eb.Protocol())
	}
	mux := can.NewMux(eb, nil)
	defer mux.Close()
	h := j1939.NewHandler(j1939.NewCANLink(mux, j1939.AddrTool1, nil))
	defer h.Close()

	// Broadcasts arrive through the monitor.
	deadline := time.Now().Add(5 * time.Second)
	for h.Describe().Address == "" && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(h.Describe().Address, "0x00") {
		t.Fatalf("no traffic: %+v", h.Describe())
	}
	var vals []float64
	for time.Now().Before(deadline) {
		v, _ := h.Read(ctx, []string{"j1939.spn190", "j1939.spn110"})
		if v[0].OK && v[1].OK {
			vals = []float64{v[0].V, v[1].V}
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(vals) == 0 || vals[0] < 300 {
		t.Fatalf("live values through the monitor: %v", vals)
	}

	// Requests go through the adapter, multi-packet answers included.
	codes, err := h.ReadDTC(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, c := range codes {
		got[c.Code] = c.Active
	}
	for _, want := range []string{"SPN 3251 FMI 0", "SPN 110 FMI 16", "SPN 100 FMI 1", "SPN 4364 FMI 18"} {
		if _, ok := got[want]; !ok {
			t.Errorf("code %s missing: %v", want, got)
		}
	}
	if !got["SPN 110 FMI 16"] || got["SPN 100 FMI 1"] {
		t.Errorf("active flags: %v", got)
	}
	info, err := h.Identify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	vin := ""
	for _, it := range info {
		if strings.HasPrefix(it.Key, "vin.") {
			vin = it.Value
		}
	}
	if vin != e.VIN {
		t.Fatalf("VIN %q through the ELM327 (multi-packet answer): %+v", vin, info)
	}
	if v, err := eb.Voltage(ctx); err != nil || v < 11 {
		t.Fatalf("voltage while listening: %v %v", v, err)
	}
	if err := h.ClearDTC(ctx); err != nil {
		t.Fatal(err)
	}
	codes, err = h.ReadDTC(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range codes {
		if c.Active || c.Code == "SPN 100 FMI 1" {
			t.Errorf("after clearing: %s active=%v", c.Code, c.Active)
		}
	}
	// The monitor keeps running after the requests.
	before := len(h.Latest())
	time.Sleep(300 * time.Millisecond)
	if v, _ := h.Read(ctx, []string{"j1939.spn190"}); !v[0].OK || before == 0 {
		t.Fatalf("values after the requests: %+v", v)
	}
}

func TestELM327Monitor(t *testing.T) {
	t.Parallel()
	_, _, dev := newELMTruck(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// At the wrong bit rate nothing is heard (and nothing is sent).
	eb, err := dev.OpenBus(ctx, elm327.BusConfig{Bitrate: 500000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eb.Recv(ctx, 500*time.Millisecond); !errors.Is(err, can.ErrTimeout) {
		t.Fatalf("500 kbit/s on a 250 kbit/s bus: %v", err)
	}
	eb.Close()

	eb, err = dev.OpenBus(ctx, elm327.BusConfig{Bitrate: 250000})
	if err != nil {
		t.Fatal(err)
	}
	defer eb.Close()
	if eb.Requests() {
		t.Fatal("the plain monitor sends requests")
	}
	seen := map[uint32]bool{}
	end := time.Now().Add(3 * time.Second)
	for len(seen) < 3 && time.Now().Before(end) {
		f, err := eb.Recv(ctx, time.Second)
		if err != nil {
			continue
		}
		if !f.Ext || f.Len != 8 {
			t.Fatalf("frame %s %x", f.IDText(), f.Payload())
		}
		pgn, _, _, _ := j1939.Decode(f.ID)
		seen[pgn] = true
	}
	if !seen[61444] {
		t.Fatalf("EEC1 not heard: %v", seen)
	}
	if err := eb.Send(ctx, can.NewFrame(0x7DF, false, []byte{2, 1, 0})); !errors.Is(err, elm327.ErrListenOnly) {
		t.Fatalf("send while monitoring: %v", err)
	}
	if v, err := eb.Voltage(ctx); err != nil || v < 11 {
		t.Fatalf("voltage: %v %v", v, err)
	}
	if _, err := eb.Recv(ctx, time.Second); err != nil {
		t.Fatalf("monitor after the voltage: %v", err)
	}
}
