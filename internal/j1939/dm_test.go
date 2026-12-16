package j1939

import "testing"

func TestParseDM5(t *testing.T) {
	// 2 active, 1 previously active, HD OBD; misfire, fuel and components
	// supported and complete; exhaust gas sensor and EGR (byte 5), boost,
	// particulate filter, NOx and NMHC (byte 6) supported; the particulate
	// filter monitor not complete.
	r, ok := ParseDM5([]byte{2, 1, 20, 0x07, 0xA0, 0x1E, 0x00, 0x04})
	if !ok || r.Active != 2 || r.Previous != 1 || r.Compliance != 20 {
		t.Fatalf("%+v %v", r, ok)
	}
	got := map[string]bool{}
	for _, m := range r.Monitors {
		got[m.ID] = m.Complete
	}
	want := map[string]bool{"misfire": true, "fuel": true, "components": true, "egs": true, "egr": true,
		"boost": true, "dpf": false, "nox": true, "nmhc": true}
	if len(got) != len(want) {
		t.Fatalf("monitors %+v", r.Monitors)
	}
	for id, complete := range want {
		if c, ok := got[id]; !ok || c != complete {
			t.Errorf("monitor %s: got %v (present %v), want %v", id, c, ok, complete)
		}
	}
	// Not available everywhere: no monitors, no counts.
	r, ok = ParseDM5([]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF})
	if !ok || r.Active != -1 || r.Previous != -1 || len(r.Monitors) != 0 {
		t.Fatalf("not available: %+v", r)
	}
	if _, ok := ParseDM5([]byte{1, 2, 3}); ok {
		t.Fatal("short DM5 accepted")
	}
}

func TestParseDM19(t *testing.T) {
	d := []byte{0x4D, 0x3C, 0x2B, 0x1A}
	d = append(d, []byte("SIMCAL-ECM-0042\x00")...)
	d = append(d, 0x01, 0x00, 0x00, 0x00)
	d = append(d, []byte("TRANS-7       \x00\x00")...)
	c := ParseDM19(d)
	if len(c) != 2 || c[0].CVN != 0x1A2B3C4D || c[0].CalID != "SIMCAL-ECM-0042" || c[1].CalID != "TRANS-7" || c[1].CVN != 1 {
		t.Fatalf("%+v", c)
	}
}

func TestParseDM21(t *testing.T) {
	r, ok := ParseDM21([]byte{120, 0, 0xB8, 0x3D, 95, 0, 0xFF, 0xFF})
	if !ok || r.DistanceMIL != 120 || r.DistanceClear != 15800 || r.MinutesMIL != 95 || r.MinutesClear != -1 {
		t.Fatalf("%+v", r)
	}
}

func TestParseDM20(t *testing.T) {
	d := []byte{0x2C, 0x03, 0x80, 0x02,
		0xF2, 0x0B, 0x1F, 210, 0, 0x80, 0x02, // SPN 3058: 210 / 640
		0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, // unused record
	}
	p, ok := ParseDM20(d)
	if !ok || p.IgnitionCycles != 812 || p.Conditions != 640 || len(p.Ratios) != 1 {
		t.Fatalf("%+v", p)
	}
	if r := p.Ratios[0]; r.SPN != 3058 || r.Num != 210 || r.Den != 640 {
		t.Fatalf("%+v", r)
	}
}

func TestParseDM4(t *testing.T) {
	rpm := uint16(1450 / 0.125)
	speed := uint16(72 * 256)
	f := []byte{110, 0, 16, 2, 0, 60, byte(rpm), byte(rpm >> 8), 62, 144, byte(speed), byte(speed >> 8), 0xAA}
	d := append([]byte{byte(len(f))}, f...)
	frames := ParseDM4(d)
	if len(frames) != 1 || frames[0].Code.SPN != 110 || frames[0].Code.FMI != 16 || frames[0].Code.OC != 2 {
		t.Fatalf("%+v", frames)
	}
	want := map[string]float64{"j1939.spn102": 120, "j1939.spn190": 1450, "j1939.spn92": 62, "j1939.spn110": 104, "j1939.spn84": 72}
	if len(frames[0].Values) != len(want) {
		t.Fatalf("values %+v", frames[0].Values)
	}
	for _, v := range frames[0].Values {
		if w, ok := want[v.ID]; !ok || v.V != w || !v.OK {
			t.Errorf("%s = %v, want %v", v.ID, v.V, w)
		}
	}
	// No frame stored: an empty record.
	if frames := ParseDM4([]byte{0, 0, 0, 0, 0, 0, 0, 0}); len(frames) != 0 {
		t.Fatalf("empty DM4: %+v", frames)
	}
}
