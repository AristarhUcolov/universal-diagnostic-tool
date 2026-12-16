package server

import (
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/garage"
)

// TestUnitKey checks that a vehicle without a VIN is known again on the
// next visit: counters, distances, the units that answered in time and
// the adapter must not change what the control unit is known by.
func TestUnitKey(t *testing.T) {
	d := ecu.Description{Name: "Engine", Address: "0x00"}
	visit := func(ign, km, units, session, adapter string) []ecu.InfoItem {
		return []ecu.InfoItem{
			{Key: "protocol", Value: "SAE J1939 via " + adapter},
			{Key: "keybytes", Value: adapter},
			{Key: "software.00", Value: "ABC 1.2"},
			{Key: "calid.00", Value: "CAL123"},
			{Key: "controllers", Value: units},
			{Key: "units", Value: units},
			{Key: "ign.00", Value: ign},
			{Key: "obdcond.00", Value: ign},
			{Key: "iumpr.00.5318", Value: ign + " / 9"},
			{Key: "milkm.00", Value: km},
			{Key: "clearkm.00", Value: km},
			{Key: "milmin.00", Value: km},
			{Key: "clearmin.00", Value: km},
			{Key: "DID.F186", Value: session},
			{Key: "ident.error", Value: "timeout " + km},
		}
	}
	first, strong := unitKey(d, visit("10", "120 km", "0x00, 0x03", "01", "PCAN"))
	later, _ := unitKey(d, visit("57", "9000 km", "0x00", "03", "J2534"))
	if first != later || !strong {
		t.Errorf("the same unit is known differently (strong %v):\n%s\n%s", strong, first, later)
	}
	other := visit("10", "120 km", "0x00", "01", "PCAN")
	other[3].Value = "CAL999"
	if k, _ := unitKey(d, other); k == first {
		t.Error("another calibration is known as the same unit")
	}
	if k, _ := unitKey(ecu.Description{Name: "Engine", Address: "0x01"}, visit("10", "120 km", "0x00", "01", "PCAN")); k == first {
		t.Error("another address is known as the same unit")
	}

	// What every car with the unit tells is not enough.
	if _, strong := unitKey(d, []ecu.InfoItem{{Key: "definition", Value: "Январь-4"}, {Key: "version", Value: "0x41"}, {Key: "protocol", Value: "K-Line"}}); strong {
		t.Error("a vehicle is known by the description of its unit alone")
	}
	// The OBD-II view lists the units that answered as its address.
	obd1 := ecu.Description{ID: "obd", Name: "OBD-II / EOBD", Address: "7E8, 7E9"}
	obd2 := ecu.Description{ID: "obd", Name: "OBD-II / EOBD", Address: "7E8"}
	items := []ecu.InfoItem{{Key: "calid.7E8", Value: "X"}}
	if a, _ := unitKey(obd1, items); func() bool { b, _ := unitKey(obd2, items); return a != b }() {
		t.Error("the OBD-II view is known by the units that answered")
	}
	if unitRef(obd1) != unitRef(obd2) || unitRef(d) != "Engine@0x00" {
		t.Errorf("unit references %q %q %q", unitRef(obd1), unitRef(obd2), unitRef(d))
	}
}

// TestPlaceholderVIN leaves out the VIN of a unit where it was never
// written.
func TestPlaceholderVIN(t *testing.T) {
	for _, c := range []struct {
		vin  string
		want string
	}{
		{"XTH31100041234567", "XTH31100041234567"},
		{"00000000000000000", ""},
		{"FFFFFFFFFFFFFFFFF", ""},
		{"11111111111111111", ""},
	} {
		if got := vinFromItems([]ecu.InfoItem{{Key: "vin", Value: c.vin}}); got != c.want {
			t.Errorf("%s: got %q", c.vin, got)
		}
	}
}

// TestGarageOrder sends a reading, a clearing and a reading right after
// one another, as the page does after "Clear" while the vehicle is still
// being identified: the history must keep them in that order.
func TestGarageOrder(t *testing.T) {
	s, base := newTestServer(t)
	s.gst.sim.Store(true)
	connectTo(t, base, s.Token, `{"adapter":"sim","profile":"obd","simVariant":"can"}`)
	sess := s.mgr.session()
	e := sess.ECUs()[0]
	const car = "vin-XTH31100041234567"
	for run := 0; run < 5; run++ {
		s.gst.mu.Lock()
		s.gst.sess, s.gst.who = nil, garage.Identity{} // identify again
		s.gst.mu.Unlock()
		_ = s.garage.Delete(car)
		s.garageRecord(sess, e, []dtc.DTC{{Code: "P0001"}}, false)
		s.garageRecord(sess, e, nil, true)
		s.garageRecord(sess, e, []dtc.DTC{{Code: "P0002"}}, false)
		var u *garage.Unit
		deadline := time.Now().Add(10 * time.Second)
		for u == nil || !u.Rechecked {
			if time.Now().After(deadline) {
				t.Fatalf("run %d: the history is not complete: %+v", run, u)
			}
			time.Sleep(20 * time.Millisecond)
			if v, err := s.garage.Get(car); err == nil && len(v.Visits) == 1 && len(v.Visits[0].Units) == 1 {
				u = v.Visits[0].Units[0]
			}
		}
		if len(u.Found) != 1 || u.Found[0].Code != "P0001" || len(u.After) != 1 || u.After[0].Code != "P0002" || u.Cleared.IsZero() {
			t.Fatalf("run %d: found %v, after %v, cleared %v", run, u.Found, u.After, u.Cleared)
		}
	}
}

// TestGarageSkipsSimulator: trying the simulator adds nothing to the
// user's history.
func TestGarageSkipsSimulator(t *testing.T) {
	s, base := newTestServer(t)
	id := connectTo(t, base, s.Token, `{"adapter":"sim","profile":"obd","simVariant":"can"}`)
	do(t, "GET", base+"/api/ecu/"+id+"/dtc", "", s.Token, "")
	s.stopGarage() // waits for what was queued
	if list, err := s.garage.List(); err != nil || len(list) != 0 {
		t.Errorf("the simulator is in the garage: %v %v", list, err)
	}
}
