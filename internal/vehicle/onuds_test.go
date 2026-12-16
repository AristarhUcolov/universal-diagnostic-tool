package vehicle

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
)

// TestOBDonUDS connects the simulated car of model year 2027, which
// speaks OBD on UDS (SAE J1979-2) only, and reads everything the classic
// OBD handler reads: identification, codes, readiness, values, the
// snapshot of a code; then clears the codes.
func TestOBDonUDS(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := Connect(ctx, Config{Adapter: AdapterSim, Profile: ProfileOBD, SimVariant: "can-onuds"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e, err := s.ECU("")
	if err != nil {
		t.Fatal(err)
	}
	h := e.Handler()
	d := h.Describe()
	if !strings.Contains(d.Name, "J1979-2") || d.Address != "7E8, 7E9" || slices.Contains(d.Capabilities, ecu.CapTests) {
		t.Fatalf("description: %+v", d)
	}

	items, err := h.Identify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range items {
		got[it.Key] = it.Value
	}
	for key, want := range map[string]string{
		"vin": "XTH31100041234567", "calid.7E8": "SIMCAL0107000000", "cvn.7E8": "1A2B3C4D",
		"ecuname.7E9": "TCM-TransmissionCtl", "ign.7E8": "812", "iumpr.7E8.cat1": "120 / 450 = 0.27",
	} {
		if got[key] != want {
			t.Errorf("%s = %q, want %q", key, got[key], want)
		}
	}

	codes, err := h.ReadDTC(ctx)
	if err != nil || len(codes) == 0 {
		t.Fatalf("codes: %+v %v", codes, err)
	}
	for _, c := range codes {
		if !c.Known || c.Source != "7E8" || c.Raw == "" {
			t.Errorf("code %+v", c)
		}
	}
	perm := false
	for _, c := range codes {
		if c.Permanent && slices.Contains(c.Flags, dtc.FlagPermanent) {
			perm = true
		}
	}
	if !perm {
		t.Errorf("no permanent code: %+v", codes)
	}

	mil, _, mons, err := h.(ecu.ReadinessReader).Readiness(ctx)
	if err != nil || len(mons) == 0 {
		t.Fatalf("readiness: %v %v", mons, err)
	}
	_ = mil

	vals, err := h.Read(ctx, []string{"obd.0C", "obd.05", "obd.0D"})
	if err != nil || len(vals) != 3 {
		t.Fatalf("values: %+v %v", vals, err)
	}
	for _, v := range vals {
		if !v.OK {
			t.Errorf("value %s not read", v.ID)
		}
	}
	if rpm := vals[0].V; rpm < 500 || rpm > 7000 {
		t.Errorf("engine speed %v", rpm)
	}

	ff, err := h.(ecu.FreezeFrameReader).FreezeFrame(ctx)
	if err != nil || len(ff) < 4 || ff[0].ID != "freeze.dtc" {
		t.Fatalf("snapshot: %+v %v", ff, err)
	}
	for _, v := range ff[1:] {
		if v.ID == "obd.0C" && v.V != 2150 {
			t.Errorf("snapshot engine speed %v, want 2150", v.V)
		}
	}

	if err := h.ClearDTC(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := h.ReadDTC(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// A fault that is still there comes back at once, as pending only.
	for _, c := range after {
		if c.Confirmed || c.Permanent {
			t.Errorf("code after clearing: %+v", c)
		}
	}
	if len(after) >= len(codes) {
		t.Errorf("%d codes before clearing, %d after", len(codes), len(after))
	}
}
