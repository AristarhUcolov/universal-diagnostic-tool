package j1587

import (
	"bytes"
	"context"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

// The examples of SAE J1587 appendix A (PID 194).
func TestChecksumExamples(t *testing.T) {
	for _, tc := range []struct {
		msg []byte
		sum byte
	}{
		{[]byte{128, 190, 32, 28, 100, 70}, 220},
		{[]byte{128, 194, 2, 100, 33}, 55},
		{[]byte{128, 194, 2, 100, 35}, 53},
		{[]byte{128, 190, 32, 28, 100, 20}, 14},
		{[]byte{128, 190, 32, 28}, 134},
	} {
		if got := Checksum(tc.msg); got != tc.sum {
			t.Errorf("Checksum(% d) = %d, want %d", tc.msg, got, tc.sum)
		}
		m, err := Decode(append(append([]byte(nil), tc.msg...), tc.sum))
		if err != nil || m.MID != 128 || !bytes.Equal(m.Data, tc.msg[1:]) {
			t.Errorf("Decode: %+v, %v", m, err)
		}
	}
	if _, err := Decode([]byte{128, 190, 32, 28, 135}); err != ErrChecksum {
		t.Errorf("a damaged message decodes: %v", err)
	}
}

func TestSplit(t *testing.T) {
	// Engine speed 1800 rpm and oil pressure 241.5 kPa, then the oil
	// pressure code, a page 2 parameter and a variable-length one.
	data := []byte{190, 32, 28, 100, 70, 194, 2, 100, 33, 255, 0x9B, 0x10, 0x27, 237, 3, 'A', 'B', 'C'}
	ps, ok := Split(data)
	if !ok || len(ps) != 5 {
		t.Fatalf("Split = %+v, %v", ps, ok)
	}
	want := []Param{{190, []byte{32, 28}}, {100, []byte{70}}, {194, []byte{100, 33}}, {256 + 0x9B, []byte{0x10, 0x27}}, {237, []byte("ABC")}}
	for i, w := range want {
		if ps[i].PID != w.PID || !bytes.Equal(ps[i].Data, w.Data) {
			t.Errorf("param %d = %+v, want %+v", i, ps[i], w)
		}
	}
	if v, _ := LiveByPID(190).Decode(ps[0].Data); v != 1800 {
		t.Errorf("engine speed %v", v)
	}
	if v, _ := LiveByPID(100).Decode(ps[1].Data); math.Abs(v-241.5) > 0.01 {
		t.Errorf("oil pressure %v", v)
	}
	// A message that ends inside a parameter keeps what came before.
	ps, ok = Split([]byte{190, 32, 28, 168, 0x10})
	if ok || len(ps) != 1 {
		t.Errorf("truncated: %+v, %v", ps, ok)
	}
	// The data link escape carries the rest of the message.
	ps, ok = Split([]byte{84, 100, 254, 1, 2, 3})
	if !ok || len(ps) != 2 || ps[1].PID != 254 || !bytes.Equal(ps[1].Data, []byte{1, 2, 3}) {
		t.Errorf("escape: %+v, %v", ps, ok)
	}
	// AppendParam is the reverse.
	var b []byte
	for _, p := range want {
		b = AppendParam(b, p.PID, p.Data)
	}
	if !bytes.Equal(b, []byte{190, 32, 28, 100, 70, 194, 2, 100, 33, 255, 0x9B, 0x10, 0x27, 237, 3, 'A', 'B', 'C'}) {
		t.Errorf("AppendParam: % X", b)
	}
}

func TestCodes(t *testing.T) {
	cs := ParseCodes([]byte{100, 33})
	if len(cs) != 1 || cs[0].SID || cs[0].ID != 100 || cs[0].FMI != 1 || !cs[0].Active || cs[0].Count != -1 || cs[0].String() != "PID 100 FMI 1" {
		t.Fatalf("oil pressure code: %+v", cs)
	}
	// An inactive SID 254 FMI 12 with a count of 3, and an active page 2
	// PID (411 = 256 + 155) without one.
	cs = ParseCodes([]byte{254, 0x80 | 0x40 | 0x20 | 0x10 | 12, 3, 155, 0x03})
	if len(cs) != 2 {
		t.Fatalf("codes: %+v", cs)
	}
	if !cs[0].SID || cs[0].ID != 254 || cs[0].FMI != 12 || cs[0].Active || cs[0].Count != 3 || cs[0].String() != "SID 254 FMI 12" {
		t.Errorf("SID code: %+v", cs[0])
	}
	if cs[1].SID || cs[1].ID != 411 || cs[1].FMI != 3 || !cs[1].Active {
		t.Errorf("page 2 code: %+v", cs[1])
	}
	if got := EncodeCodes(cs); !bytes.Equal(got, []byte{254, 0xFC, 3, 155, 0x03}) {
		t.Errorf("EncodeCodes: % X", got)
	}
	if len(ParseCodes(nil)) != 0 {
		t.Error("no data must mean no codes")
	}
}

func TestSections(t *testing.T) {
	// The standard's example: PID 243 in three sections (b = 0x20, 0x21,
	// 0x22), 33 bytes in all.
	full := []byte("\x80CMMNS*ISX-450ST*12345678901234\x00\x00")[:33]
	var s Sections
	now := time.Now()
	parts := [][]byte{
		append([]byte{243, 0x20, 33}, full[:14]...),
		append([]byte{243, 0x21}, full[14:29]...),
		append([]byte{243, 0x22}, full[29:]...),
	}
	for i, p := range parts {
		got, ok := s.Add(128, false, p, now)
		if ok != (i == 2) {
			t.Fatalf("section %d: ok %v", i, ok)
		}
		if ok && (got.PID != 243 || !bytes.Equal(got.Data, full)) {
			t.Errorf("reassembled %d % X", got.PID, got.Data)
		}
	}
	// A section out of order is dropped.
	s.Add(128, false, parts[0], now)
	if _, ok := s.Add(128, false, parts[2], now); ok {
		t.Error("a missing middle section was not noticed")
	}
}

func TestNames(t *testing.T) {
	if MIDName(128).Get("en") != "Engine #1" || MIDName(136).Get("ru") != "Тормоза тягача (ABS)" {
		t.Errorf("MID names: %v, %v", MIDName(128), MIDName(136))
	}
	if PIDName(190).Get("ru") != "Обороты двигателя" || PIDName(411).Get("en") != "Recirculated Engine Exhaust Gas Differential Pressure" {
		t.Errorf("PID names: %v, %v", PIDName(190), PIDName(411))
	}
	// SIDs depend on the unit.
	if n, ok := SIDName(128, 1); !ok || n.Get("en") != "Injector Cylinder #1" {
		t.Errorf("engine SID 1: %v", n)
	}
	if n, ok := SIDName(136, 2); !ok || n.Get("en") != "Wheel Sensor ABS Axle 1 Right" {
		t.Errorf("brakes SID 2: %v", n)
	}
	if n, ok := SIDName(130, 254); !ok || n.Get("ru") != "Блок управления #1" {
		t.Errorf("common SID 254: %v", n)
	}
	if _, ok := SIDName(140, 120); ok {
		t.Error("an unknown SID is named")
	}
	if FMIName(5).Get("en") != "Current below normal or open circuit" {
		t.Errorf("FMI 5: %v", FMIName(5))
	}
	// Every parameter, subsystem and unit has a Russian name.
	tb := load()
	for n, v := range tb.mid {
		if v.Get("ru") == v.Get("en") {
			t.Errorf("MID %d has no Russian name", n)
		}
	}
	for n, v := range tb.pid {
		if v.Get("ru") == v.Get("en") {
			t.Errorf("PID %d has no Russian name", n)
		}
	}
	for u, sids := range tb.sid {
		for n, v := range sids {
			if v.Get("ru") == v.Get("en") {
				t.Errorf("SID %d of %d has no Russian name", n, u)
			}
		}
	}
	if len(tb.mid) < 120 || len(tb.pid) < 320 || len(tb.fmi) != 16 {
		t.Errorf("tables: %d MIDs, %d PIDs, %d FMIs", len(tb.mid), len(tb.pid), len(tb.fmi))
	}
}

func TestLiveDecode(t *testing.T) {
	// Coolant 212 °F = 100 °C; oil temperature -40 °F (signed, 0.25 °F) =
	// -40 °C; fuel rate 1000 bits = 59.14 l/h; total distance.
	if v, _ := LiveByPID(110).Decode([]byte{212}); math.Abs(v-100) > 0.01 {
		t.Errorf("coolant %v", v)
	}
	if v, _ := LiveByPID(175).Decode([]byte{0x60, 0xFF}); math.Abs(v+40) > 0.01 { // -160 * 0.25 °F
		t.Errorf("oil temperature %v", v)
	}
	if v, _ := LiveByPID(183).Decode([]byte{0xE8, 0x03}); math.Abs(v-59.14) > 0.01 {
		t.Errorf("fuel rate %v", v)
	}
	if v, _ := LiveByPID(245).Decode([]byte{0x40, 0x42, 0x0F, 0x00}); math.Abs(v-161000) > 0.1 {
		t.Errorf("distance %v", v)
	}
}

// fakeBus is a J1708 network of three units for the handler tests.
type fakeBus struct {
	mu      sync.Mutex
	in      chan Message
	sent    []Message
	codes   map[byte][]Code
	cleared map[byte]bool
	closed  chan struct{}
	once    sync.Once
}

func newFakeBus() *fakeBus {
	b := &fakeBus{in: make(chan Message, 256), closed: make(chan struct{}), cleared: map[byte]bool{},
		codes: map[byte][]Code{
			MIDEngine:       {{ID: 100, FMI: 1, Active: true, Count: -1}, {SID: true, ID: 21, FMI: 2, Active: false, Count: 4}},
			MIDTransmission: nil,
			MIDBrakes:       {{SID: true, ID: 3, FMI: 5, Active: true, Count: 1}},
		}}
	return b
}

func (b *fakeBus) push(mid byte, data []byte) {
	b.in <- Message{MID: mid, Data: data, Time: time.Now()}
}

func (b *fakeBus) answer(mid byte, pid int) {
	switch pid {
	case PIDDiag:
		b.mu.Lock()
		codes := b.codes[mid]
		b.mu.Unlock()
		b.push(mid, AppendParam(nil, PIDDiag, EncodeCodes(codes)))
		// Units broadcast their active codes about once a second: such a
		// broadcast right after the answer must not hide the rest.
		var active []Code
		for _, c := range codes {
			if c.Active {
				active = append(active, c)
			}
		}
		if len(active) > 0 {
			b.push(mid, AppendParam(nil, PIDDiag, EncodeCodes(active)))
		}
	case PIDVIN:
		if mid == MIDEngine {
			b.push(mid, AppendParam(nil, PIDVIN, []byte("1FUJA6CK12LJ12345")))
		}
	case PIDComponent:
		// Long enough to need sections.
		id := []byte("\x80DDC  *6067WK60*06R0123456*")
		b.push(mid, AppendParam(nil, PIDMultisection, append([]byte{243, 0x10, byte(len(id))}, id[:14]...)))
		b.push(mid, AppendParam(nil, PIDMultisection, append([]byte{243, 0x11}, id[14:]...)))
	case 247:
		b.push(mid, AppendParam(nil, 247, []byte{0x20, 0xA1, 0x07, 0x00})) // 500000 * 0.05 h
	}
}

func (b *fakeBus) Send(ctx context.Context, m Message) error {
	b.mu.Lock()
	b.sent = append(b.sent, m)
	b.mu.Unlock()
	if m.MID != MIDTool || m.Priority != PriorityDiagnosis {
		return nil
	}
	ps, _ := Split(m.Data)
	for _, p := range ps {
		switch p.PID {
		case PIDRequest:
			for _, mid := range []byte{MIDEngine, MIDTransmission, MIDBrakes} {
				if mid == MIDBrakes && p.Data[0] == PIDDiag {
					continue // the brakes answer only when asked by name
				}
				b.answer(mid, int(p.Data[0]))
			}
		case PIDRequestFrom:
			b.answer(p.Data[1], int(p.Data[0]))
		case PIDDiagRequest:
			mid := p.Data[0]
			if p.Data[2]&0xC0 == 0x80 && mid != MIDTransmission {
				b.mu.Lock()
				var keep []Code
				for _, c := range b.codes[mid] {
					if c.Active {
						keep = append(keep, c)
					}
				}
				b.codes[mid] = keep
				b.cleared[mid] = true
				b.mu.Unlock()
				b.push(mid, AppendParam(nil, PIDDiagResponse, []byte{0, 0x80}))
			}
		}
	}
	return nil
}

func (b *fakeBus) Recv(ctx context.Context, timeout time.Duration) (Message, error) {
	select {
	case m := <-b.in:
		return m, nil
	case <-b.closed:
		return Message{}, ErrClosed
	case <-time.After(timeout):
		return Message{}, ErrTimeout
	case <-ctx.Done():
		return Message{}, ctx.Err()
	}
}

func (b *fakeBus) Name() string { return "fake J1708" }

func (b *fakeBus) Close() error {
	b.once.Do(func() { close(b.closed) })
	return nil
}

func TestHandler(t *testing.T) {
	defer func(a, o time.Duration) { waitAll, waitOne = a, o }(waitAll, waitOne)
	waitAll, waitOne = 300*time.Millisecond, 200*time.Millisecond
	bus := newFakeBus()
	h := NewHandler(bus)
	defer h.Close()
	// The units broadcast: engine speed and coolant from the engine, the
	// transmission oil temperature, road speed from engine and cluster.
	bus.push(MIDEngine, []byte{190, 0x40, 0x1F, 110, 190, 84, 100})
	bus.push(MIDTransmission, []byte{177, 0x10, 0x01}) // 68 °F
	bus.push(MIDBrakes, []byte{84, 99})
	bus.push(MIDTool, []byte{0, 190}) // another tester: not a unit
	deadline := time.Now().Add(time.Second)
	for !strings.Contains(h.Describe().Address, "136") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := h.Describe().Address; got != "MID 128, 130, 136" {
		t.Fatalf("units %q", got)
	}
	ctx := context.Background()
	vals, err := h.Read(ctx, []string{"j1587.pid190", "j1587.pid110", "j1587.pid177", "j1587.pid84", "j1587.pid96", "j1587.pid247", "other"})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		v  float64
		ok bool
	}{{2000, true}, {87.78, true}, {20, true}, {80.5, true}, {0, false}, {25000, true}, {0, false}}
	for i, w := range want {
		if vals[i].OK != w.ok || math.Abs(vals[i].V-w.v) > 0.01 {
			t.Errorf("%s = %v (%v), want %v", vals[i].ID, vals[i].V, vals[i].OK, w.v)
		}
	}
	codes, err := h.ReadDTC(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range codes {
		got = append(got, c.Source+": "+c.Code+" "+c.Desc.Get("en")+" / "+c.Detail.Get("en")+" oc="+c.Extra["oc"]+" active="+map[bool]string{true: "yes", false: "no"}[c.Active])
	}
	if len(got) != 3 || got[0] != "MID 128 Engine #1: PID 100 FMI 1 Engine Oil Pressure / Data valid but below normal operational range oc= active=yes" ||
		got[1] != "MID 128 Engine #1: SID 21 FMI 2 Engine Position Sensor / Data erratic, intermittent, or incorrect oc=4 active=no" ||
		got[2] != "MID 136 Brakes, Power Unit: SID 3 FMI 5 Wheel Sensor ABS Axle 2 Left / Current below normal or open circuit oc=1 active=yes" {
		t.Errorf("codes:\n%s", strings.Join(got, "\n"))
	}
	items, err := h.Identify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	info := map[string]string{}
	for _, it := range items {
		info[it.Key] = it.Value
	}
	if info["vin.128"] != "1FUJA6CK12LJ12345" || info["component.128"] != "DDC / 6067WK60 / 06R0123456" || info["hours.128"] != "25000.0 h" {
		t.Errorf("identification: %v", info)
	}
	// Clearing: the transmission does not confirm, the others do; the
	// inactive engine code goes, the active ones stay.
	if err := h.ClearDTC(ctx); err != nil {
		t.Fatal(err)
	}
	codes, _ = h.ReadDTC(ctx)
	if len(codes) != 2 {
		t.Errorf("after clearing %d codes", len(codes))
	}
	// The terminal asks for a parameter and refuses immobiliser ones.
	raw, err := h.Raw(ctx, []byte{247, 128})
	if err != nil || !bytes.Equal(raw, []byte{128, 0x20, 0xA1, 0x07, 0x00}) {
		t.Errorf("Raw: % X, %v", raw, err)
	}
	if _, err := h.Raw(ctx, []byte{224}); err == nil {
		t.Error("the immobiliser security code was requested")
	}
	bus.mu.Lock()
	defer bus.mu.Unlock()
	for _, m := range bus.sent {
		if m.MID != MIDTool || m.Priority != PriorityDiagnosis {
			t.Errorf("sent as MID %d priority %d", m.MID, m.Priority)
		}
	}
}
