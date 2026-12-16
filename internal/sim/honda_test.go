package sim

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/honda"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/kwp2000"
)

func TestHonda(t *testing.T) {
	t.Parallel()
	bus := fastBus()
	defer bus.Close()
	e := NewEngine()
	node := NewHondaNode(e)
	node.SleepAfter = 400 * time.Millisecond
	bus.Attach(node)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// The 25 ms pulse of a KWP2000 fast init does not wake the unit.
	if l, err := kwp2000.Open(ctx, bus, kwp2000.Config{Target: 0x12, Tester: 0xF1, Init: kwp2000.InitFast, StartComm: true}, nil); err == nil {
		l.Close()
		t.Fatal("the Honda unit answered a KWP2000 fast init")
	}
	time.Sleep(300 * time.Millisecond)

	link, err := honda.Open(ctx, bus, nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err := honda.NewHandler(ctx, link)
	if err != nil {
		t.Fatal(err)
	}
	items, err := h.Identify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var table string
	for _, it := range items {
		if it.Key == "livetable" {
			table = it.Value
		}
	}
	if table != "10" {
		t.Fatalf("engine table %q, want 10 (table 11 answers empty): %+v", table, items)
	}

	ids := []string{"honda.rpm", "honda.ect", "honda.iat", "honda.battery", "honda.map", "honda.speed", honda.ParamSwitch}
	vals, err := h.Read(ctx, ids)
	if err != nil || len(vals) != len(ids) {
		t.Fatalf("read: %+v %v", vals, err)
	}
	for _, v := range vals {
		if !v.OK {
			t.Fatalf("%s not read: %+v", v.ID, vals)
		}
	}
	st := e.State()
	near := func(name string, got, want, tol float64) {
		t.Helper()
		if math.Abs(got-want) > tol {
			t.Errorf("%s = %.2f, simulated %.2f", name, got, want)
		}
	}
	near("engine speed", vals[0].V, motoRPM(st), 150)
	near("coolant", vals[1].V, st.CoolantC, 1.5)
	near("intake air", vals[2].V, st.IntakeC, 1.5)
	near("battery", vals[3].V, st.BatteryV, 0.15)
	near("manifold pressure", vals[4].V, st.MAPkPa, 1.5)
	near("speed", vals[5].V, st.SpeedKmh, 1.5)
	if vals[6].L.Get("en") == "" || vals[6].Raw != "01" {
		t.Errorf("switches: %+v", vals[6])
	}

	codes, err := h.ReadDTC(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"7-2": true, "54-1": false, "11-1": false}
	if len(codes) != len(want) {
		t.Fatalf("codes %+v", codes)
	}
	for _, c := range codes {
		active, ok := want[c.Code]
		if !ok || c.Active != active || !c.Known || c.Desc.Get("ru") == "" || c.Family != dtc.FamilyHonda {
			t.Errorf("code %+v", c)
		}
	}

	if _, err := h.Raw(ctx, []byte{0x27, 0x01}); !errors.Is(err, honda.ErrRefused) {
		t.Errorf("security access sent: %v", err)
	}
	if resp, err := h.Raw(ctx, []byte{0x71, 0x11}); err != nil || len(resp) != 2 {
		t.Errorf("raw 71 11: % X %v", resp, err)
	}

	// The unit falls asleep; the next request wakes it up again.
	time.Sleep(600 * time.Millisecond)
	if err := h.KeepAlive(ctx); err != nil {
		t.Fatalf("after the unit fell asleep: %v", err)
	}

	if err := h.ClearDTC(ctx); err != nil {
		t.Fatal(err)
	}
	codes, err = h.ReadDTC(ctx)
	if err != nil || len(codes) != 1 || codes[0].Code != "7-2" || !codes[0].Active {
		t.Fatalf("after clearing (the fault present now stays): %+v %v", codes, err)
	}
}
