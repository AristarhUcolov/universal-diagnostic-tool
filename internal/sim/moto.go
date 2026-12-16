package sim

import (
	"math"
	"sync"
)

// Simulated motorcycle engine control units on the K-Line. Their
// protocols are known from community reverse engineering only (see the
// definitions suzuki-sds and kawasaki-kds); the simulators answer the
// same way, so that the program's side can be tested end to end.

// motoRPM: the simulated car engine idles at about 800 rpm, a motorcycle
// at about 1200.
func motoRPM(s State) float64 { return s.RPM * 1.5 }

func motoGear(s State) byte {
	if s.SpeedKmh < 1 {
		return 0
	}
	g := 1 + int(s.SpeedKmh/30)
	if g > 6 {
		g = 6
	}
	return byte(g)
}

func clampByte(v float64) byte {
	v = math.Round(v)
	switch {
	case v < 0:
		return 0
	case v > 255:
		return 255
	}
	return byte(v)
}

// SuzukiApp answers like a Suzuki SDS engine control unit (address 0x12):
// identification 1A 91, all live data in local identifier 08 (50 bytes),
// trouble codes with the standard KWP2000 services 18 and 14.
type SuzukiApp struct {
	Engine *Engine
	mu     sync.Mutex
	codes  [][2]byte
}

// NewSuzukiApp returns the unit with two stored codes (P0351 ignition
// coil, P0130 oxygen sensor).
func NewSuzukiApp(e *Engine) *SuzukiApp {
	return &SuzukiApp{Engine: e, codes: [][2]byte{{0x03, 0x51}, {0x01, 0x30}}}
}

func (a *SuzukiApp) block08() []byte {
	s := a.Engine.State()
	d := make([]byte, 50)
	d[10] = clampByte(s.SpeedKmh / 2)
	rpm := uint16(math.Round(motoRPM(s) * 255 / 100))
	d[11], d[12] = byte(rpm>>8), byte(rpm)
	d[13] = clampByte(s.ThrottlePct*201/125 + 55)
	d[15] = clampByte(s.CoolantC*1.6 + 48)
	d[16] = clampByte(s.IntakeC*1.6 + 48)
	d[18] = clampByte(s.BatteryV * 255 / 20)
	d[20] = motoGear(s)
	d[40] = clampByte(s.ThrottlePct * 0.6 * 2.55)
	return d
}

func (a *SuzukiApp) Handle(req []byte, t Transport, functional bool) [][]byte {
	if len(req) == 0 || functional {
		return nil
	}
	switch {
	case req[0] == 0x1A && len(req) >= 2 && req[1] == 0x91:
		return [][]byte{append([]byte{0x5A, 0x91}, []byte("32920-17G20")...)}
	case req[0] == 0x21 && len(req) >= 2 && req[1] == 0x08:
		return [][]byte{append([]byte{0x61, 0x08}, a.block08()...)}
	case req[0] == 0x18:
		a.mu.Lock()
		defer a.mu.Unlock()
		out := []byte{0x58, byte(len(a.codes))}
		for _, c := range a.codes {
			out = append(out, c[0], c[1], 0xA0)
		}
		return [][]byte{out}
	case req[0] == 0x14:
		a.mu.Lock()
		a.codes = nil
		a.mu.Unlock()
		return [][]byte{{0x54, 0x00, 0x00}}
	}
	return [][]byte{{0x7F, req[0], 0x11}}
}

// KawasakiApp answers like a Kawasaki KDS engine control unit (address
// 0x11): nothing but StartDiagnosticSession 10 80 before the session is
// open, then one live value per local identifier, service codes with
// service 13.
type KawasakiApp struct {
	Engine  *Engine
	mu      sync.Mutex
	session bool
	codes   []byte
}

// NewKawasakiApp returns the unit with one current code: 33, oxygen
// sensor.
func NewKawasakiApp(e *Engine) *KawasakiApp {
	return &KawasakiApp{Engine: e, codes: []byte{0x33}}
}

func (a *KawasakiApp) Handle(req []byte, t Transport, functional bool) [][]byte {
	if len(req) == 0 || functional {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if req[0] == 0x10 {
		if len(req) >= 2 && req[1] == 0x80 {
			a.session = true
			return [][]byte{{0x50, 0x80}}
		}
		return [][]byte{{0x7F, 0x10, 0x12}}
	}
	if !a.session {
		return [][]byte{{0x7F, req[0], 0x22}} // conditions not correct
	}
	s := a.Engine.State()
	switch req[0] {
	case 0x21:
		if len(req) < 2 {
			return [][]byte{{0x7F, 0x21, 0x13}}
		}
		var data []byte
		switch req[1] {
		case 0x06:
			data = []byte{clampByte(s.CoolantC*1.6 + 48)}
		case 0x07:
			data = []byte{clampByte(s.IntakeC*1.6 + 48)}
		case 0x09:
			rpm := int(math.Round(motoRPM(s)))
			data = []byte{byte(rpm / 100), byte(rpm % 100)}
		case 0x0A:
			data = []byte{clampByte(s.BatteryV * 12.75)}
		case 0x0B:
			data = []byte{motoGear(s)}
		case 0x0C:
			v := uint16(math.Round(s.SpeedKmh * 2))
			data = []byte{byte(v >> 8), byte(v)}
		default:
			return [][]byte{{0x7F, 0x21, 0x12}}
		}
		return [][]byte{append([]byte{0x61, req[1]}, data...)}
	case 0x13:
		out := []byte{0x53, byte(len(a.codes))}
		for _, c := range a.codes {
			out = append(out, c, 0x01)
		}
		return [][]byte{out}
	case 0x14:
		a.codes = nil
		return [][]byte{{0x54, 0x01}}
	}
	return [][]byte{{0x7F, req[0], 0x11}}
}
