package sim

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/can"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j1939"
)

func TestJ1939(t *testing.T) {
	bus := NewCANBus(250000)
	defer bus.Close()
	e := NewEngine()
	bus.AttachJ1939Engine(e)
	mux := can.NewMux(bus.Endpoint("tester"), nil)
	link := j1939.NewCANLink(mux, j1939.AddrTool1, nil)
	ctx := context.Background()
	if err := link.ClaimAddress(ctx); err != nil {
		t.Fatal(err)
	}
	h := j1939.NewHandler(link)
	defer h.Close()
	time.Sleep(1200 * time.Millisecond)
	vals, err := h.Read(ctx, []string{"j1939.spn190", "j1939.spn110", "j1939.spn168", "j1939.spn70"})
	if err != nil {
		t.Fatal(err)
	}
	if !vals[0].OK || vals[0].V < 300 || vals[0].V > 2000 {
		t.Fatalf("engine speed %+v", vals[0])
	}
	if !vals[1].OK || vals[1].V < e.State().CoolantC-2 {
		t.Fatalf("coolant %+v", vals[1])
	}
	if !vals[3].OK || vals[3].V != 1 {
		t.Fatalf("parking brake %+v", vals[3])
	}
	codes, err := h.ReadDTC(ctx)
	if err != nil || len(codes) != 4 {
		t.Fatalf("dtc %+v %v", codes, err)
	}
	byCode := map[string]dtc.DTC{}
	for _, c := range codes {
		byCode[c.Code] = c
	}
	// SPN 3251 is active (DM1) and permanent (DM28): one code, both flags.
	if c := byCode["SPN 3251 FMI 0"]; !c.Active || !c.Permanent {
		t.Fatalf("active and permanent code: %+v", c)
	}
	if c := byCode["SPN 4364 FMI 18"]; !c.Pending || c.Active || c.Confirmed {
		t.Fatalf("pending code (DM6): %+v", c)
	}
	if c := byCode["SPN 100 FMI 1"]; c.Active || !c.Confirmed {
		t.Fatalf("previously active code: %+v", c)
	}
	info, _ := h.Identify(ctx)
	got := map[string]string{}
	for _, it := range info {
		got[it.Key] = it.Value
	}
	if got["vin.00"] != e.VIN {
		t.Fatalf("VIN not received (BAM): %+v", info)
	}
	if got["calid.00"] != "SIMCAL-ECM-0042" || got["cvn.00"] != "1A2B3C4D" {
		t.Fatalf("calibration (DM19): %+v", got)
	}
	if got["milkm.00"] != "120 km" || got["obd.00"] != "HD OBD" || got["ign.00"] != "812" {
		t.Fatalf("DM21 / DM5 / DM20: %+v", got)
	}
	mil, count, mons, err := h.Readiness(ctx)
	if err != nil || count != 2 || mil || len(mons) != 9 {
		t.Fatalf("readiness %v %d %+v %v", mil, count, mons, err)
	}
	ff, err := h.FreezeFrame(ctx)
	if err != nil || len(ff) != 6 || ff[0].ID != "freeze.dtc" || !strings.HasPrefix(ff[0].Text, "SPN 110 FMI 16") {
		t.Fatalf("freeze frame (DM4) %+v %v", ff, err)
	}
	if err := h.ClearDTC(ctx); err != nil {
		t.Fatal(err)
	}
	// The permanent code stays after clearing: the controller removes it
	// itself once it has seen the fault gone.
	codes, _ = h.ReadDTC(ctx)
	if len(codes) != 1 || !codes[0].Permanent || codes[0].Active {
		t.Fatalf("after clearing: %+v", codes)
	}
	if _, _, mons, _ := h.Readiness(ctx); len(mons) != 9 {
		t.Fatalf("readiness after clearing: %+v", mons)
	} else {
		open := 0
		for _, m := range mons {
			if !m.Complete {
				open++
			}
		}
		if open != 6 {
			t.Fatalf("after clearing %d monitors not complete, want 6: %+v", open, mons)
		}
	}
	if ff, _ := h.FreezeFrame(ctx); len(ff) != 0 {
		t.Fatalf("freeze frame after clearing: %+v", ff)
	}
}

func TestJ1939IDs(t *testing.T) {
	m := j1939.Message{PGN: 61444, Priority: 3, Src: 0x00, Dst: 0xFF}
	if id := m.ID(); id != 0x0CF00400 {
		t.Fatalf("EEC1 id %08X", id)
	}
	pgn, prio, src, dst := j1939.Decode(0x18EA00F9)
	if pgn != j1939.PGNRequest || prio != 6 || src != 0xF9 || dst != 0x00 {
		t.Fatalf("decode %d %d %X %X", pgn, prio, src, dst)
	}
}

// TestJ1939OnePacketPerCTS: a sender that allows one packet per CTS
// (RTS byte 5 = 1) gets a new CTS after every packet, and the message
// arrives whole.
func TestJ1939OnePacketPerCTS(t *testing.T) {
	bus := NewCANBus(250000)
	defer bus.Close()
	ecu := can.NewMux(bus.Endpoint("ecu"), nil)
	sub := ecu.Subscribe(func(f *can.Frame) bool { return f.Ext }, 64)
	defer sub.Close()
	ctx := context.Background()
	pgn := uint32(65242) // software identification
	payload := []byte("UDT*TEST*SOFTWARE*ID*")
	packets := (len(payload) + 6) / 7
	frame := func(p uint32, data []byte) can.Frame {
		return can.NewFrame(j1939.Message{PGN: p, Priority: 7, Src: 0x00, Dst: j1939.AddrTool1}.ID(), true, data)
	}
	// The tester listens before the sender starts.
	link := j1939.NewCANLink(can.NewMux(bus.Endpoint("tester"), nil), j1939.AddrTool1, nil)
	defer link.Close()
	ctsSeen := 0
	go func() {
		rts := []byte{16, byte(len(payload)), 0, byte(packets), 1, byte(pgn), byte(pgn >> 8), byte(pgn >> 16)}
		_ = ecu.Send(ctx, frame(j1939.PGNTPCM, rts))
		for {
			f, err := sub.Recv(ctx, 2*time.Second)
			if err != nil {
				return
			}
			p, _, _, _ := j1939.Decode(f.ID)
			d := f.Payload()
			if p != j1939.PGNTPCM || len(d) < 3 || d[0] != 17 {
				continue
			}
			ctsSeen++
			if d[1] != 1 {
				t.Errorf("CTS asks for %d packets, the sender allows 1", d[1])
			}
			n := int(d[2]) - 1
			dt := make([]byte, 8)
			dt[0] = byte(n + 1)
			for j := 0; j < 7; j++ {
				if k := n*7 + j; k < len(payload) {
					dt[1+j] = payload[k]
				} else {
					dt[1+j] = 0xFF
				}
			}
			_ = ecu.Send(ctx, frame(j1939.PGNTPDT, dt))
		}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m, err := link.Recv(ctx, time.Until(deadline))
		if err != nil {
			t.Fatal(err)
		}
		if m.PGN == pgn {
			if string(m.Data) != string(payload) || ctsSeen != packets {
				t.Fatalf("got %q after %d CTS, want %q after %d", m.Data, ctsSeen, payload, packets)
			}
			return
		}
	}
	t.Fatal("no message")
}
