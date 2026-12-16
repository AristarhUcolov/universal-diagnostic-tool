package uds

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hexutil.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseSnapshotIDs(t *testing.T) {
	ids, err := ParseSnapshotIDs(mustHex(t, "59 03 C0 31 16 01 C0 31 16 02 01 00 00 01"))
	if err != nil || len(ids) != 3 {
		t.Fatalf("%v %v", ids, err)
	}
	if ids[1] != (SnapshotID{DTC: [3]byte{0xC0, 0x31, 0x16}, Record: 2}) || ids[2].DTC != [3]byte{0x01, 0x00, 0x00} {
		t.Errorf("%+v", ids)
	}
	if _, err := ParseSnapshotIDs(mustHex(t, "59 02 FF")); err == nil {
		t.Error("a 59 02 answer is not a snapshot list")
	}
}

// size knows the OBD identifiers rpm (F40C) and coolant (F405).
func size(did uint16) int {
	switch did {
	case 0xF40C:
		return 2
	case 0xF405:
		return 1
	}
	return 0
}

func dump(recs []Snapshot) string {
	var b bytes.Buffer
	for _, r := range recs {
		fmt.Fprintf(&b, "[%02X", r.Record)
		for _, d := range r.DIDs {
			fmt.Fprintf(&b, " %04X=% X", d.DID, d.Data)
		}
		if len(r.Rest) > 0 {
			fmt.Fprintf(&b, " rest=% X", r.Rest)
		}
		b.WriteString("]")
	}
	return b.String()
}

func TestParseSnapshot(t *testing.T) {
	for _, c := range []struct {
		name, resp, want string
		all, bad         bool // all: asked for all records (FF)
	}{
		{"known sizes, the last one unknown", "59 04 C0 31 16 2F 01 03 F4 0C 0B B8 F4 05 7B DD 01 00 01 86 A0",
			"[01 F40C=0B B8 F405=7B DD01=00 01 86 A0]", false, false},
		{"the last one unknown, all records asked", "59 04 C0 31 16 2F 01 02 F4 0C 0B B8 DD 01 00 01 02 01 F4 0D 40",
			"[01 F40C=0B B8 rest=DD 01 00 01 02 01 F4 0D 40]", true, false},
		{"unknown size in the middle", "59 04 C0 31 16 2F 01 02 DD 01 00 01 86 A0 F4 0C 0B B8",
			"[01 rest=DD 01 00 01 86 A0 F4 0C 0B B8]", false, false},
		{"two records", "59 04 C0 31 16 2F 01 01 F4 0C 0B B8 02 02 F4 0C 0F A0 F4 05 5A",
			"[01 F40C=0B B8][02 F40C=0F A0 F405=5A]", true, false},
		{"count not told", "59 04 C0 31 16 2F 01 00 F4 0C 0B B8 F4 05 7B", "[01 F40C=0B B8 F405=7B]", false, false},
		{"no snapshot stored", "59 04 C0 31 16 2F", "", false, false},
		{"data ends early", "59 04 C0 31 16 2F 01 02 F4 0C 0B", "[01]", false, true},
		{"identifier ends early", "59 04 C0 31 16 2F 01 02 F4 0C 0B B8 F4", "[01 F40C=0B B8]", false, true},
		{"not a snapshot", "59 02 FF C0 31 16 2F", "", false, true},
	} {
		status, recs, err := ParseSnapshot(mustHex(t, c.resp), size, !c.all)
		if (err != nil) != c.bad {
			t.Errorf("%s: error %v", c.name, err)
		}
		if got := dump(recs); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
		if !c.bad && status != 0x2F {
			t.Errorf("%s: status %02X", c.name, status)
		}
	}
}

func TestParseExtData(t *testing.T) {
	status, data, err := ParseExtData(mustHex(t, "59 06 C0 31 16 2F 01 05 02 28"))
	if err != nil || status != 0x2F || !bytes.Equal(data, []byte{0x01, 0x05, 0x02, 0x28}) {
		t.Errorf("%02X % X %v", status, data, err)
	}
	if _, _, err := ParseExtData(mustHex(t, "59 04 C0 31 16 2F")); err == nil {
		t.Error("a 59 04 answer is not extended data")
	}
}
