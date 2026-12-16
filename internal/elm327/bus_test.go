package elm327

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/can"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
)

func TestParseLine(t *testing.T) {
	for _, c := range []struct {
		line  string
		j1939 bool
		id    string // IDText of the frame, "" when no frame
		data  string
		count int
	}{
		{"7E8 03 41 0D 00 00 00 00 00", false, "7E8", "03 41 0D 00 00 00 00 00", 0},
		{"7E80341", false, "7E8", "03 41", 0},
		{"18DAF1100341", false, "18DAF110", "03 41", 0},
		{"18 FE CA 00 00 FF 00 00 00 00 FF FF", true, "18FECA00", "00 FF 00 00 00 00 FF FF", 0},
		// SAE J1939 header formatting (AT JHF1): priority, PGN, source.
		{"6 0FECA 00 00 FF 00 00 00 00 FF FF", true, "18FECA00", "00 FF 00 00 00 00 FF FF", 0},
		{"7 0EBF9 00 01 04 FF 50 00 04 0B 54", true, "1CEBF900", "01 04 FF 50 00 04 0B 54", 0},
		{"012", true, "", "", 18},
		{"7E8", false, "7E8", "", 0},
		{"18FECA00 00 FF <RX ERROR", true, "", "", 0},
		{"FFFFFFFF00", false, "", "", 0},
		{"7E8 01 02 03 04 05 06 07 08 09", false, "", "", 0},
		{"BUFFER FULL", true, "", "", 0},
		{"STOPPED", false, "", "", 0},
		{"CAN ERROR", false, "", "", 0},
		{"NO DATA", true, "", "", 0},
		{"ELM327 v1.5", false, "", "", 0},
		{"?", false, "", "", 0},
		{"OK", true, "", "", 0},
	} {
		f, n, ok := parseLine(c.line, c.j1939)
		if c.id == "" {
			if ok || n != c.count {
				t.Errorf("%q: frame %s count %d", c.line, f.IDText(), n)
			}
			continue
		}
		if !ok || f.IDText() != c.id || hexutil.Format(f.Payload()) != c.data {
			t.Errorf("%q: %v %s [%s]", c.line, ok, f.IDText(), hexutil.Format(f.Payload()))
		}
	}
	if f, _, ok := parseLine("7E8 RTR", false); !ok || !f.RTR || f.Len != 0 {
		t.Errorf("remote frame: %v %+v", ok, f)
	}
}

func TestPBDivisor(t *testing.T) {
	for br, want := range map[int]int{500000: 1, 250000: 2, 125000: 4, 83333: 6, 50000: 10, 33333: 15, 1000000: 0, 0: 0, 7812: 64, 7000: 0} {
		if got := pbDivisor(br); got != want {
			t.Errorf("%d: %d, want %d", br, got, want)
		}
	}
}

func j1939Script() map[string]string {
	ok := "OK\r\r>"
	return map[string]string{"ATD": ok, "ATE0": ok, "ATL0": ok, "ATH1": ok, "ATD0": ok, "ATCSM1": ok,
		"ATSPA": ok, "ATJHF0": ok, "ATAT0": ok, "ATST32": ok, "ATJTM5": ok, "ATS0": ok, "ATRV": "12.4V\r\r>"}
}

// The monitor starts again after BUFFER FULL, and stops for a command
// with a space (a carriage return would repeat AT MA).
func TestBusBufferFull(t *testing.T) {
	p, d := newScript(j1939Script())
	p.monitors = []string{
		"18FEF100FFFFFFFFFFFFFFFF\r18F00400F07D7DE012FF0FFF\rBUFFER FULL\r\r>",
		"18F00400F07D7D0013FF0FFF\r",
	}
	ctx := context.Background()
	b, err := d.OpenBus(ctx, BusConfig{J1939: true})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var ids []string
	for len(ids) < 3 {
		f, err := b.Recv(ctx, 2*time.Second)
		if err != nil {
			t.Fatalf("after %v: %v", ids, err)
		}
		ids = append(ids, f.IDText())
	}
	if strings.Join(ids, " ") != "18FEF100 18F00400 18F00400" || b.full.Load() != 1 {
		t.Fatalf("frames %v, BUFFER FULL %d", ids, b.full.Load())
	}
	if v, err := b.Voltage(ctx); err != nil || v != 12.4 {
		t.Fatalf("voltage %v %v", v, err)
	}
	p.mu.Lock()
	cmds := strings.Join(p.cmds, " ")
	p.mu.Unlock()
	if !strings.Contains(cmds, "ATMA ATMA ATRV") {
		t.Fatalf("commands %q", cmds)
	}
}

// A multi-packet answer is printed as the byte count and the packets;
// the announcement is made up again so that the packets are put
// together (the DM2 example of the ELM327 data sheet).
func TestBusRequestMultiPacket(t *testing.T) {
	script := j1939Script()
	script["ATSHEA00F9"] = "OK\r\r>"
	script["00FECB"] = "012\r1CEBF9000104FF5000040B54\r1CEBF900020000015F050231\r1CEBF900036D050303FFFFFF\r\r>"
	p, d := newScript(script)
	ctx := context.Background()
	b, err := d.OpenBus(ctx, BusConfig{J1939: true})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.Send(ctx, can.NewFrame(0x18EA00F9, true, []byte{0xCB, 0xFE, 0x00})); err != nil {
		t.Fatal(err)
	}
	f, err := b.Recv(ctx, time.Second)
	if err != nil || f.IDText() != "1CECF900" || hexutil.Format(f.Payload()) != "10 12 00 03 FF CB FE 00" {
		t.Fatalf("announcement %s [%s] %v", f.IDText(), hexutil.Format(f.Payload()), err)
	}
	for i := 1; i <= 3; i++ {
		f, err := b.Recv(ctx, time.Second)
		if err != nil || f.IDText() != "1CEBF900" || f.Data[0] != byte(i) {
			t.Fatalf("packet %d: %s [%s] %v", i, f.IDText(), hexutil.Format(f.Payload()), err)
		}
	}
	// Flow control is the adapter's business; other frames cannot go.
	if err := b.Send(ctx, can.NewFrame(0x1CECF9F9, true, []byte{17, 3, 1, 0xFF, 0xFF, 0xCB, 0xFE, 0})); err != nil {
		t.Fatalf("flow control: %v", err)
	}
	if err := b.Send(ctx, can.NewFrame(0x18FEF1F9, true, make([]byte, 8))); !errors.Is(err, ErrListenOnly) {
		t.Fatalf("broadcast: %v", err)
	}
	p.mu.Lock()
	cmds := strings.Join(p.cmds, " ")
	p.mu.Unlock()
	if !strings.Contains(cmds, "ATSHEA00F9 00FECB ATMA") {
		t.Fatalf("commands %q", cmds)
	}
}

// Without the J1939 protocol (clones) the adapter still listens, on
// ISO 15765 at the same bit rate, without formatting.
func TestBusFallback(t *testing.T) {
	script := j1939Script()
	delete(script, "ATSPA")
	script["ATSP9"] = "OK\r\r>"
	script["ATCAF0"] = "OK\r\r>"
	p, d := newScript(script)
	p.monitor = "18F00400F07D7DE012FF0FFF\r"
	ctx := context.Background()
	b, err := d.OpenBus(ctx, BusConfig{J1939: true})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.Requests() || b.Protocol() != "9" {
		t.Fatalf("requests %v protocol %s", b.Requests(), b.Protocol())
	}
	if f, err := b.Recv(ctx, time.Second); err != nil || f.IDText() != "18F00400" {
		t.Fatalf("%s %v", f.IDText(), err)
	}
	if err := b.Send(ctx, can.NewFrame(0x18EA00F9, true, []byte{0xCB, 0xFE, 0x00})); !errors.Is(err, ErrListenOnly) {
		t.Fatalf("request without J1939: %v", err)
	}
}

func TestEmulatorProtocolA(t *testing.T) {
	e := NewEmulator(nil)
	e.Process(context.Background(), "ATE0")
	if out := e.Process(context.Background(), "AT SP A"); !strings.Contains(out, "OK") || e.proto != 'A' || e.auto || !e.j1939() {
		t.Fatalf("SP A: %q proto %c auto %v", out, e.proto, e.auto)
	}
	if e.Process(context.Background(), "ATSPA6"); e.proto != '6' || !e.auto {
		t.Fatalf("SP A6: proto %c auto %v", e.proto, e.auto)
	}
	if e.Process(context.Background(), "ATPB4201"); e.pbOpts != 0x42 || e.bitrate('B') != 500000 {
		t.Fatalf("PB: %02X %d", e.pbOpts, e.bitrate('B'))
	}
	if out := e.Process(context.Background(), "ATSPZ"); !strings.Contains(out, "?") {
		t.Fatalf("SP Z: %q", out)
	}
}
