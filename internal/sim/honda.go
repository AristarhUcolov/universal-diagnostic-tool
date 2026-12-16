package sim

import (
	"sync"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/honda"
)

// HondaNode is a Honda motorcycle control unit (PGM-FI) on the K-Line,
// answering the way enthusiasts describe it (package honda): it wakes up
// after the line was held low for about 70 ms (a 25 ms fast-init pulse
// does not do), answers the wake-up frame and the start of the session,
// then reads tables (71 tt) and pages of trouble codes (74 and 73 pp).
// It is a CBR600RR (PC37): the engine values are in table 10.
type HondaNode struct {
	Engine *Engine
	Table  byte // the table of engine values
	// SleepAfter makes the unit fall asleep after this long without a
	// request (0: it stays awake); it then needs a new wake-up.
	SleepAfter time.Duration

	mu      sync.Mutex
	current []honda.Code
	past    []honda.Code

	in           chan kEvent
	buf          []byte
	woken, awake bool
	last         time.Time
}

// NewHondaNode creates the simulated motorcycle: the coolant temperature
// sensor reads too high a voltage now; the bank angle sensor and the
// speed sensor failed before.
func NewHondaNode(e *Engine) *HondaNode {
	return &HondaNode{Engine: e, Table: honda.TableLive2, in: make(chan kEvent, 1024),
		current: []honda.Code{{Main: 7, Sub: 2}},
		past:    []honda.Code{{Main: 54, Sub: 1}, {Main: 11, Sub: 1}}}
}

func (n *HondaNode) input() chan kEvent { return n.in }

func (n *HondaNode) run(bus *KBus) {
	for {
		ev, ok := next(bus, n.in, 0)
		if !ok {
			return
		}
		switch ev.kind {
		case evWake:
			n.buf, n.awake = nil, false
			n.woken = ev.low >= 50*time.Millisecond
		case evByte:
			if ev.baud != honda.Baud {
				n.buf = nil
				continue
			}
			n.buf = append(n.buf, ev.b)
			n.tryFrame(bus)
		case evEnd:
			n.buf = nil
		}
	}
}

func (n *HondaNode) tryFrame(bus *KBus) {
	if len(n.buf) < 2 {
		return
	}
	total := int(n.buf[1])
	if total < 3 {
		n.buf = nil
		return
	}
	if len(n.buf) < total {
		return
	}
	f := n.buf[:total]
	n.buf = append([]byte(nil), n.buf[total:]...)
	typ, payload, err := honda.Decode(f)
	if err != nil {
		return
	}
	rtyp := byte(honda.TypeResponse)
	var resp []byte
	switch {
	case typ == honda.TypeWake && n.woken:
		rtyp, resp = honda.TypeWakeAck, []byte{honda.TypeRequest}
	case typ != honda.TypeRequest:
		return
	case len(payload) == 2 && payload[0] == 0x00 && payload[1] == 0xF0 && n.woken:
		n.awake, n.last = true, time.Now()
		resp = []byte{0x00}
	case !n.awake:
		return
	case n.SleepAfter > 0 && time.Since(n.last) > n.SleepAfter:
		n.awake, n.woken = false, false
		return
	default:
		n.last = time.Now()
		resp = n.handle(payload)
	}
	if resp == nil {
		return
	}
	bus.sleep(15 * time.Millisecond)
	bus.emit(honda.Encode(rtyp, resp), honda.Baud)
}

func (n *HondaNode) handle(p []byte) []byte {
	if len(p) < 2 {
		return nil
	}
	switch p[0] {
	case honda.CmdTable:
		// A table the unit does not have comes back empty (HondaECU
		// probes tables this way).
		return append([]byte{honda.CmdTable, p[1]}, n.table(p[1])...)
	case honda.CmdDTCNow, honda.CmdDTCPast:
		n.mu.Lock()
		list := n.current
		if p[0] == honda.CmdDTCPast {
			list = n.past
		}
		var codes []honda.Code
		if page := int(p[1]); page >= 1 {
			for i := (page - 1) * 3; i < page*3 && i < len(list); i++ {
				codes = append(codes, list[i])
			}
		}
		n.mu.Unlock()
		out := []byte{p[0], p[1], byte(len(codes))}
		for i := 0; i < 3; i++ {
			if i < len(codes) {
				out = append(out, codes[i].Main, codes[i].Sub)
			} else {
				out = append(out, 0, 0)
			}
		}
		return out
	case honda.CmdClearDTC:
		if p[1] != 0x03 {
			return nil
		}
		// The fault present now comes back at once.
		n.mu.Lock()
		n.past = nil
		n.mu.Unlock()
		return []byte{honda.CmdClearDTC, 0x03}
	}
	return nil
}

// volts gives the byte of a sensor voltage (5 V = 256).
func volts(v float64) byte { return clampByte(v * 256 / 5) }

func (n *HondaNode) table(t byte) []byte {
	s := n.Engine.State()
	switch t {
	case honda.TableID:
		return []byte{0x01, 0x00, 0x39, 0x01, 0x01, 0x01, 0x00, 0x00}
	case n.Table:
		d := make([]byte, 20)
		rpm := uint16(motoRPM(s))
		d[0], d[1] = byte(rpm>>8), byte(rpm)
		d[2] = volts(0.47 + s.ThrottlePct/100*4.03)
		d[3] = clampByte(s.ThrottlePct * 1.6)
		// Thermistors: the hotter, the lower the voltage.
		d[4] = volts(4.6 - s.CoolantC/130*3.6)
		d[5] = clampByte(s.CoolantC + 40)
		d[6] = volts(4.6 - s.IntakeC/130*3.6)
		d[7] = clampByte(s.IntakeC + 40)
		d[8] = volts(s.MAPkPa / 105 * 4.5)
		d[9] = clampByte(s.MAPkPa)
		d[10], d[11] = 0xFF, 0xFF
		d[12] = clampByte(s.BatteryV * 10)
		d[13] = clampByte(s.SpeedKmh)
		inj := uint16(s.InjMs * 250)
		d[14], d[15] = byte(inj>>8), byte(inj)
		d[16] = 0x80
		return d
	case honda.TableSwitch:
		sw := byte(1) // neutral
		if motoGear(s) > 0 {
			sw = 0
		}
		run := byte(0)
		if s.Running {
			run = 1
		}
		return []byte{sw, 0, 0, 0, run, 0}
	}
	return nil
}
