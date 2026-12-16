package ecu

import "testing"

// Codes whose tests have not run yet (status 0x50) are not faults.
func TestParseUDSSkipsNotFaults(t *testing.T) {
	resp := []byte{0x59, 0x02, 0xFF,
		0x01, 0x23, 0x00, 0x09, // P0123 confirmed, failed now
		0x04, 0x20, 0x00, 0x50, // P0420 tests not complete
		0x03, 0x00, 0x00, 0x28, // P0300 confirmed, failed since clearing
		0x01, 0x71, 0x00, 0x00, // P0171 no status bits
	}
	codes, err := ParseDTCAnswer("uds", resp)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range codes {
		got = append(got, c.Code)
	}
	if len(got) != 2 || got[0] != "P0123" || got[1] != "P0300" {
		t.Fatalf("codes %v, want [P0123 P0300]", got)
	}
	if !codes[0].Active || !codes[0].Confirmed || codes[1].Active {
		t.Errorf("status flags wrong: %+v / %+v", codes[0], codes[1])
	}
}

// The KWP2000 status sets the flags from scratch.
func TestParseKWPStatus(t *testing.T) {
	codes, err := ParseDTCAnswer("kwp", []byte{0x58, 0x02, 0x01, 0x30, 0xE0, 0x01, 0x71, 0x20})
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 2 {
		t.Fatalf("got %d codes", len(codes))
	}
	if c := codes[0]; c.Code != "P0130" || !c.Active || !c.MIL {
		t.Errorf("first code %+v", c)
	}
	if c := codes[1]; c.Code != "P0171" || c.Active || c.MIL || !c.Confirmed {
		t.Errorf("second code %+v", c)
	}
}
