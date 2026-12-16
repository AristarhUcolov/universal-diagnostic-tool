package sim

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j1587"
)

// J1708Bus is a simulated J1708 network of a truck from about 2000: an
// engine (MID 128), an automatic transmission (MID 130) and an ABS
// controller (MID 136). They broadcast their parameters, answer
// requests (PID 0 and 128) and clear their code counts (PID 195).
type J1708Bus struct {
	Engine *Engine
	mu     sync.Mutex
	codes  map[byte][]j1587.Code
	ends   []*j1708End
	done   chan struct{}
	once   sync.Once
}

// NewJ1708Bus starts the units.
func NewJ1708Bus(e *Engine) *J1708Bus {
	b := &J1708Bus{Engine: e, done: make(chan struct{}), codes: map[byte][]j1587.Code{
		j1587.MIDEngine: {
			{ID: 111, FMI: 1, Active: true, Count: 1},           // coolant level low
			{SID: true, ID: 6, FMI: 5, Active: false, Count: 3}, // injector cylinder 6, open circuit
		},
		j1587.MIDTransmission: nil,
		j1587.MIDBrakes: {
			{SID: true, ID: 3, FMI: 2, Active: true, Count: 7}, // wheel sensor axle 2 left, erratic
		},
	}}
	go b.broadcast()
	return b
}

// Link returns the tester's connection to the bus.
func (b *J1708Bus) Link() j1587.Link {
	e := &j1708End{bus: b, in: make(chan j1587.Message, 512), closed: make(chan struct{})}
	b.mu.Lock()
	b.ends = append(b.ends, e)
	b.mu.Unlock()
	return e
}

// Close stops the units.
func (b *J1708Bus) Close() { b.once.Do(func() { close(b.done) }) }

// put sends one message from a unit to every tester; a full receive
// buffer loses it, as a slow adapter would.
func (b *J1708Bus) put(mid byte, data []byte) {
	m := j1587.Message{MID: mid, Data: data, Time: time.Now()}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.ends {
		select {
		case e.in <- m:
		default:
		}
	}
}

// param sends one parameter, in sections when it does not fit in a
// J1708 message (21 bytes with MID and checksum).
func (b *J1708Bus) param(mid byte, pid int, data []byte) {
	if one := j1587.AppendParam(nil, pid, data); len(one) <= 19 {
		b.put(mid, one)
		return
	}
	for _, s := range j1587.Sectioned(pid, data) {
		b.put(mid, s)
	}
}

func jle16(v float64) []byte {
	u := uint16(math.Max(0, math.Min(65535, math.Round(v))))
	return []byte{byte(u), byte(u >> 8)}
}

func jle16s(v float64) []byte {
	i := int16(math.Max(-32768, math.Min(32767, math.Round(v))))
	return []byte{byte(i), byte(uint16(i) >> 8)}
}

func jle32(v float64) []byte {
	u := uint32(math.Max(0, math.Round(v)))
	return []byte{byte(u), byte(u >> 8), byte(u >> 16), byte(u >> 24)}
}

func ju8(v float64) []byte { return []byte{byte(math.Max(0, math.Min(255, math.Round(v))))} }

func fahrenheit(c float64) float64 { return c*9/5 + 32 }

// value returns a unit's parameter, or nil when the unit does not have
// it.
func (b *J1708Bus) value(mid byte, pid int) []byte {
	s := b.Engine.State()
	rpm := s.RPM * 0.75 // diesels idle lower
	switch mid {
	case j1587.MIDEngine:
		switch pid {
		case 190:
			return jle16(rpm / 0.25)
		case 84:
			return ju8(s.SpeedKmh / 0.805)
		case 91:
			return ju8(s.PedalPct / 0.4)
		case 92:
			return ju8(s.LoadPct / 0.5)
		case 110:
			return ju8(fahrenheit(s.CoolantC))
		case 175:
			return jle16s(fahrenheit(s.OilC) / 0.25)
		case 174:
			return jle16s(fahrenheit(35) / 0.25)
		case 105:
			return ju8(fahrenheit(s.IntakeC + 8))
		case 100:
			return ju8((180 + rpm*0.12) / 3.45)
		case 102:
			return ju8((20 + s.ThrottlePct*1.5) / 0.862)
		case 108:
			return ju8(s.BaroKPa / 0.431)
		case 168:
			return jle16(s.BatteryV * 2 / 0.05)
		case 183:
			return jle16(s.FuelLh * 3.2 / (16.428e-6 * 3600))
		case 171:
			return jle16s(fahrenheit(s.AmbientC) / 0.25)
		case 96:
			return ju8(s.FuelLevelPct / 0.5)
		case 111:
			return ju8(62 / 0.5)
		case 245:
			return jle32(486213.5 / 0.161)
		case 247:
			return jle32(12345.6 / 0.05)
		case 250:
			return jle32(152340 / 0.473)
		case j1587.PIDVIN:
			return []byte("1FUJA6CK1YLA12345")
		case j1587.PIDComponent:
			return append([]byte{j1587.MIDEngine}, "DDC  *Series 60*06R0412345*"...)
		case j1587.PIDSoftware:
			return []byte("DDEC IV 24.00*")
		}
	case j1587.MIDTransmission:
		switch pid {
		case 191:
			return jle16(s.SpeedKmh * 32 / 0.25)
		case 177:
			return jle16s(fahrenheit(s.OilC-12) / 0.25)
		case j1587.PIDComponent:
			return append([]byte{j1587.MIDTransmission}, "ALLSN*WTEC III*6510412345*"...)
		}
	case j1587.MIDBrakes:
		switch pid {
		case j1587.PIDComponent:
			return append([]byte{j1587.MIDBrakes}, "MERWB*4S/4M ABS*ABS0012345*"...)
		}
	}
	return nil
}

func (b *J1708Bus) diag(mid byte) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return j1587.EncodeCodes(b.codes[mid])
}

func (b *J1708Bus) activeDiag(mid byte) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	var active []j1587.Code
	for _, c := range b.codes[mid] {
		if c.Active {
			active = append(active, c)
		}
	}
	if len(active) == 0 {
		return nil
	}
	return j1587.EncodeCodes(active)
}

func (b *J1708Bus) broadcast() {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	group := func(mid byte, pids ...int) {
		var data []byte
		for _, pid := range pids {
			if v := b.value(mid, pid); v != nil {
				data = j1587.AppendParam(data, pid, v)
			}
		}
		if len(data) > 0 {
			b.put(mid, data)
		}
	}
	for n := 1; ; n++ {
		select {
		case <-b.done:
			return
		case <-tick.C:
		}
		group(j1587.MIDEngine, 190, 84, 91, 92)
		group(j1587.MIDTransmission, 191)
		if n%10 == 0 {
			group(j1587.MIDEngine, 110, 175, 174, 105)
			group(j1587.MIDEngine, 100, 102, 108, 168, 183)
			group(j1587.MIDTransmission, 177)
			for _, mid := range []byte{j1587.MIDEngine, j1587.MIDBrakes} {
				if d := b.activeDiag(mid); d != nil {
					b.param(mid, j1587.PIDDiag, d)
				}
			}
		}
		if n%100 == 0 {
			group(j1587.MIDEngine, 171, 96, 111, 245)
		}
	}
}

// request answers one request from a tester.
func (b *J1708Bus) request(pid int, target int) {
	for _, mid := range []byte{j1587.MIDEngine, j1587.MIDTransmission, j1587.MIDBrakes} {
		if target >= 0 && int(mid) != target {
			continue
		}
		if pid == j1587.PIDDiag {
			b.param(mid, pid, b.diag(mid))
			continue
		}
		if v := b.value(mid, pid); v != nil {
			b.param(mid, pid, v)
		}
	}
}

// clear forgets the counts of a unit's inactive codes; active faults
// stay, as on a real unit.
func (b *J1708Bus) clear(mid byte) {
	b.mu.Lock()
	codes, ok := b.codes[mid]
	if ok {
		var keep []j1587.Code
		for _, c := range codes {
			if c.Active {
				keep = append(keep, c)
			}
		}
		b.codes[mid] = keep
	}
	b.mu.Unlock()
	if ok {
		b.put(mid, j1587.AppendParam(nil, j1587.PIDDiagResponse, []byte{0, 0x80}))
	}
}

// j1708End is a tester's end of the simulated bus.
type j1708End struct {
	bus    *J1708Bus
	in     chan j1587.Message
	closed chan struct{}
	once   sync.Once
}

func (e *j1708End) Name() string { return "Simulated J1708" }

func (e *j1708End) Send(ctx context.Context, m j1587.Message) error {
	select {
	case <-e.closed:
		return j1587.ErrClosed
	default:
	}
	ps, _ := j1587.Split(m.Data)
	// The units answer in their own time, between their broadcasts.
	go func() {
		time.Sleep(15 * time.Millisecond)
		for _, p := range ps {
			switch {
			case p.PID == j1587.PIDRequest && len(p.Data) == 1:
				e.bus.request(int(p.Data[0]), -1)
			case p.PID == j1587.PIDRequestFrom && len(p.Data) == 2:
				e.bus.request(int(p.Data[0]), int(p.Data[1]))
			case p.PID == j1587.PIDDiagRequest && len(p.Data) == 3 && p.Data[2]&0xC0 == 0x80:
				e.bus.clear(p.Data[0])
			}
		}
	}()
	return nil
}

func (e *j1708End) Recv(ctx context.Context, timeout time.Duration) (j1587.Message, error) {
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case m := <-e.in:
		return m, nil
	case <-e.closed:
		return j1587.Message{}, j1587.ErrClosed
	case <-e.bus.done:
		return j1587.Message{}, j1587.ErrClosed
	case <-t.C:
		return j1587.Message{}, j1587.ErrTimeout
	case <-ctx.Done():
		return j1587.Message{}, ctx.Err()
	}
}

func (e *j1708End) Close() error {
	e.once.Do(func() { close(e.closed) })
	return nil
}
