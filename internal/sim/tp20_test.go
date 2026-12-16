package sim

import (
	"context"
	"testing"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/can"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/tp20"
)

func TestTP20(t *testing.T) {
	bus := NewCANBus(500000)
	defer bus.Close()
	e := NewEngine()
	bus.AttachTP20(0x01, &VAGApp{Engine: e})
	mux := can.NewMux(bus.Endpoint("tester"), nil)
	ctx := context.Background()
	c, err := tp20.Connect(ctx, mux, 0x01, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := diag.Request(ctx, c, []byte{0x10, 0x89}, diag.DefaultTiming()); err != nil {
		t.Fatal(err)
	}
	id, err := diag.Request(ctx, c, []byte{0x1A, 0x9B}, diag.DefaultTiming())
	if err != nil || len(id) < 30 {
		t.Fatalf("ident %q %v", id, err)
	}
	dtcs, err := diag.Request(ctx, c, []byte{0x18, 0x02, 0xFF, 0x00}, diag.DefaultTiming())
	if err != nil || dtcs[1] != 2 {
		t.Fatalf("dtc % X %v", dtcs, err)
	}
	if err := c.KeepAlive(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestTP20RealSetup replays the channel setup of a real car (the public
// trace: "201 00 D0 00 03 40 07 01", then the tester sends on 0x740 and
// the module answers on 0x300) and checks that the tester picks the
// identifiers the same way.
func TestTP20RealSetup(t *testing.T) {
	bus := NewCANBus(500000)
	defer bus.Close()
	ecu := can.NewMux(bus.Endpoint("ecu"), nil)
	sub := ecu.Subscribe(func(f *can.Frame) bool { return !f.Ext && (f.ID == 0x200 || f.ID == 0x740 || f.ID == 0x300) }, 64)
	defer sub.Close()
	ctx := context.Background()
	got := make(chan uint32, 1)
	go func() {
		for {
			f, err := sub.Recv(ctx, 2e9)
			if err != nil {
				return
			}
			p := f.Payload()
			switch {
			case f.ID == 0x200 && len(p) >= 2 && p[1] == 0xC0:
				_ = ecu.Send(ctx, can.NewFrame(0x201, false, []byte{0x00, 0xD0, 0x00, 0x03, 0x40, 0x07, 0x01}))
			case len(p) > 0 && p[0] == 0xA0:
				got <- f.ID
				_ = ecu.Send(ctx, can.NewFrame(0x300, false, []byte{0xA1, 0x0F, 0x8A, 0xFF, 0x4A, 0xFF}))
				return
			}
		}
	}()
	mux := can.NewMux(bus.Endpoint("tester"), nil)
	c, err := tp20.Connect(ctx, mux, 0x01, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if id := <-got; id != 0x740 {
		t.Fatalf("channel parameters sent on %03X, want 740", id)
	}
}
