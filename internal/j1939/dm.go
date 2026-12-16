package j1939

import (
	"fmt"
	"strings"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// Diagnostic messages of SAE J1939-73 beyond DM1–DM3 and DM11. The
// layouts follow J1939-73 as summarised in the AUTOSAR J1939 diagnostic
// communication manager specification; they have not been checked on a
// real truck yet.
const (
	PGNDM4  = 65229 // freeze frame parameters
	PGNDM5  = 65230 // diagnostic readiness 1
	PGNDM6  = 65231 // emission-related pending trouble codes
	PGNDM12 = 65236 // emission-related active trouble codes
	PGNDM19 = 54016 // calibration information (PDU1)
	PGNDM20 = 49664 // monitor performance ratio (PDU1)
	PGNDM21 = 49408 // diagnostic readiness 2 (PDU1)
	PGNDM23 = 64949 // emission-related previously active trouble codes
	PGNDM28 = 64896 // permanent trouble codes
)

// Readiness1 is a DM5 message: trouble code counts, the OBD requirements
// the controller was certified to, and its readiness monitors.
type Readiness1 struct {
	Active     int  // active trouble codes, -1 when not available
	Previous   int  // previously active trouble codes, -1 when not available
	Compliance byte // OBD requirements (the J1979 PID 1C table), 0xFF not available
	Monitors   []ecu.Monitor
}

// Readiness monitors of DM5: the continuous ones in byte 4 (support in
// bits 1–3, "not complete" in bits 5–7), the others in bytes 5–6
// (support) and 7–8 (1 = not complete), in bit order.
var (
	dm5Continuous = []ecu.Monitor{
		{ID: "misfire", Name: i18n.T("Misfire", "Пропуски воспламенения")},
		{ID: "fuel", Name: i18n.T("Fuel system", "Топливная система")},
		{ID: "components", Name: i18n.T("Comprehensive components", "Компоненты")},
	}
	dm5Other = []ecu.Monitor{
		{ID: "cat", Name: i18n.T("Catalyst", "Нейтрализатор")},
		{ID: "hcat", Name: i18n.T("Heated catalyst", "Подогрев нейтрализатора")},
		{ID: "evap", Name: i18n.T("Evaporative system", "Система улавливания паров")},
		{ID: "air", Name: i18n.T("Secondary air system", "Подача вторичного воздуха")},
		{ID: "ac", Name: i18n.T("A/C refrigerant", "Хладагент кондиционера")},
		{ID: "egs", Name: i18n.T("Exhaust gas sensor", "Датчик ОГ")},
		{ID: "egsh", Name: i18n.T("Exhaust gas sensor heater", "Нагреватель датчика ОГ")},
		{ID: "egr", Name: i18n.T("EGR / VVT system", "Система EGR / VVT")},
		{ID: "cold", Name: i18n.T("Cold start aid", "Система облегчения пуска")},
		{ID: "boost", Name: i18n.T("Boost pressure control", "Регулирование наддува")},
		{ID: "dpf", Name: i18n.T("Particulate filter", "Сажевый фильтр")},
		{ID: "nox", Name: i18n.T("NOx catalyst / adsorber (SCR)", "Нейтрализатор NOx (SCR)")},
		{ID: "nmhc", Name: i18n.T("NMHC catalyst", "Катализатор NMHC")},
	}
)

// ParseDM5 decodes a DM5 message. ok is false when it is too short.
func ParseDM5(d []byte) (Readiness1, bool) {
	if len(d) < 8 {
		return Readiness1{}, false
	}
	count := func(b byte) int {
		if b >= 0xFB {
			return -1
		}
		return int(b)
	}
	r := Readiness1{Active: count(d[0]), Previous: count(d[1]), Compliance: d[2]}
	if d[3] != 0xFF {
		for i, m := range dm5Continuous {
			if d[3]&(1<<i) != 0 {
				m.Complete = d[3]&(0x10<<i) == 0
				r.Monitors = append(r.Monitors, m)
			}
		}
	}
	support := uint16(d[4]) | uint16(d[5])<<8
	status := uint16(d[6]) | uint16(d[7])<<8
	if support != 0xFFFF {
		for i, m := range dm5Other {
			if support&(1<<i) != 0 {
				m.Complete = status&(1<<i) == 0
				r.Monitors = append(r.Monitors, m)
			}
		}
	}
	return r, true
}

// Calibration is one record of DM19: a calibration verification number
// (a checksum of the calibration) and the calibration identifier.
type Calibration struct {
	CVN   uint32
	CalID string
}

// ParseDM19 decodes the 20-byte records of DM19.
func ParseDM19(d []byte) []Calibration {
	var out []Calibration
	for i := 0; i+20 <= len(d); i += 20 {
		cvn := uint32(d[i]) | uint32(d[i+1])<<8 | uint32(d[i+2])<<16 | uint32(d[i+3])<<24
		var id strings.Builder
		for _, c := range d[i+4 : i+20] {
			if c >= 0x20 && c < 0x7F {
				id.WriteByte(c)
			}
		}
		cal := strings.TrimSpace(id.String())
		if cal == "" && cvn == 0xFFFFFFFF {
			continue
		}
		out = append(out, Calibration{CVN: cvn, CalID: cal})
	}
	return out
}

// Readiness2 is a DM21 message. A field is -1 when not available.
type Readiness2 struct {
	DistanceMIL   int // km travelled with the warning lamp on
	DistanceClear int // km since the trouble codes were cleared
	MinutesMIL    int // engine minutes with the warning lamp on
	MinutesClear  int // engine minutes since the codes were cleared
}

// two reads a two-byte J1939 value: 0xFB00 and above mean "error" or
// "not available".
func two(d []byte, i int) int {
	if i+1 >= len(d) {
		return -1
	}
	v := int(d[i]) | int(d[i+1])<<8
	if v >= 0xFB00 {
		return -1
	}
	return v
}

// ParseDM21 decodes DM21.
func ParseDM21(d []byte) (Readiness2, bool) {
	if len(d) < 8 {
		return Readiness2{}, false
	}
	return Readiness2{DistanceMIL: two(d, 0), DistanceClear: two(d, 2), MinutesMIL: two(d, 4), MinutesClear: two(d, 6)}, true
}

// Ratio is the in-use performance of one monitor (DM20): how often it
// ran (numerator) against how often the driving conditions allowed it
// (denominator).
type Ratio struct {
	SPN      uint32
	Num, Den int
}

// Performance is a DM20 message.
type Performance struct {
	IgnitionCycles int // -1 when not available
	Conditions     int // "OBD monitoring conditions encountered", -1 when not available
	Ratios         []Ratio
}

// ParseDM20 decodes DM20: two counters, then 7-byte records of a monitor
// SPN (19 bits, packed as in a trouble code), numerator and denominator.
func ParseDM20(d []byte) (Performance, bool) {
	if len(d) < 4 {
		return Performance{}, false
	}
	p := Performance{IgnitionCycles: two(d, 0), Conditions: two(d, 2)}
	for i := 4; i+7 <= len(d); i += 7 {
		spn := uint32(d[i]) | uint32(d[i+1])<<8 | uint32(d[i+2]>>5)<<16
		if spn == 0x7FFFF || spn == 0 {
			continue
		}
		p.Ratios = append(p.Ratios, Ratio{SPN: spn, Num: two(d, i+3), Den: two(d, i+5)})
	}
	return p, true
}

// FreezeFrame is one frame of DM4: the trouble code it was stored for and
// the standard values recorded with it.
type FreezeFrame struct {
	Code   DTC
	Values []ecu.Value
}

// dm4Fields are the standard values of a DM4 frame after the trouble code
// and the torque mode: position in the frame (after the length byte),
// size and the SPN whose scaling they use.
var dm4Fields = []struct {
	at, size int
	spn      uint32
}{
	{5, 1, 102}, // boost pressure, 2 kPa/bit
	{6, 2, 190}, // engine speed, 0.125 rpm/bit
	{8, 1, 92},  // engine load at the current speed, 1 %/bit
	{9, 1, 110}, // engine coolant temperature, 1 °C/bit, −40 °C
	{10, 2, 84}, // vehicle speed, 1/256 km/h per bit
}

// ParseDM4 decodes the frames of DM4. Each frame starts with its length
// (the bytes after the length byte), then the trouble code, the engine
// torque mode and the standard values; the rest is manufacturer specific.
func ParseDM4(d []byte) []FreezeFrame {
	var out []FreezeFrame
	for i := 0; i < len(d); {
		n := int(d[i])
		if n < 4 || i+1+n > len(d) {
			break
		}
		f := d[i+1 : i+1+n]
		i += 1 + n
		spn := uint32(f[0]) | uint32(f[1])<<8 | uint32(f[2]>>5)<<16
		if spn == 0x7FFFF || (spn == 0 && f[2]&0x1F == 0) {
			continue
		}
		fr := FreezeFrame{Code: DTC{SPN: spn, FMI: f[2] & 0x1F, OC: f[3] & 0x7F}}
		for _, fd := range dm4Fields {
			s := SPNByNumber(fd.spn)
			if s == nil || fd.at+fd.size > len(f) {
				continue
			}
			raw := 0
			for k := fd.size - 1; k >= 0; k-- {
				raw = raw<<8 | int(f[fd.at+k])
			}
			limit := 0xFB
			if fd.size == 2 {
				limit = 0xFB00
			}
			if raw >= limit {
				continue
			}
			fr.Values = append(fr.Values, ecu.Value{ID: s.ParamID(), V: float64(raw)*s.Scale + s.Offset, OK: true,
				Raw: fmt.Sprintf("% X", f[fd.at:fd.at+fd.size])})
		}
		out = append(out, fr)
	}
	return out
}
