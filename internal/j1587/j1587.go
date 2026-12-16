// Package j1587 implements SAE J1587, the parameters and diagnostics of
// the SAE J1708 serial network (9600 baud) of North American trucks,
// buses and motor homes from about 1990 until J1939 on CAN replaced it:
// Detroit Diesel DDEC III/IV, Cummins CELECT and early ISx engines,
// Caterpillar 3176 and C-series engines, Allison WTEC transmissions,
// Meritor WABCO and Bendix ABS. Many trucks of the early 2000s carry
// both networks on the same 9-pin connector (J1708 on pins F and G).
//
// A J1708 message is the message identifier (MID) of the unit that sends
// it, parameters (a parameter identifier, PID, and its data) and a
// checksum. RP1210 adapters add and check the checksum themselves.
package j1587

import (
	"errors"
	"fmt"
	"time"
)

// Message identifiers (MID) of common units (SAE J1587 table 1).
const (
	MIDEngine       = 128
	MIDTransmission = 130
	MIDBrakes       = 136
	MIDCluster      = 140
	MIDVehicle      = 142
	MIDTool         = 172 // Off-board Diagnostics #1: this program
)

// Parameter identifiers with a special meaning.
const (
	PIDRequest        = 0   // request a parameter from every unit
	PIDRequestFrom    = 128 // request a parameter from one unit
	PIDMultisection   = 192 // a long parameter sent in sections
	PIDDiag           = 194 // diagnostic codes and occurrence counts
	PIDDiagRequest    = 195 // request a code's description or clear counts
	PIDDiagResponse   = 196 // the answer to PID 195
	PIDSoftware       = 234
	PIDVIN            = 237
	PIDComponent      = 243 // make, model, serial number
	PIDEscape         = 254 // proprietary data: the rest of the message
	PIDPage2          = 255 // the next PID is on page 2 (256-511)
	PIDMultisection2  = 448 // page 2 multisection
	PIDRequest2       = 256 // page 2 request
	PIDRequestFrom2   = 384 // page 2 request to one unit
	PriorityDiagnosis = 8
)

// Message is one J1708 message without its checksum.
type Message struct {
	MID      byte      `json:"mid"`
	Data     []byte    `json:"data"`
	Priority byte      `json:"priority,omitempty"` // 1 (highest) to 8, when sending
	Time     time.Time `json:"time"`
}

// Checksum is the two's complement of the sum of a message's bytes (MID
// and data): all bytes of a message with its checksum add up to zero.
func Checksum(b []byte) byte {
	var s byte
	for _, x := range b {
		s += x
	}
	return -s
}

// Encode returns the message as it goes on the wire: MID, data, checksum.
func (m Message) Encode() []byte {
	b := append([]byte{m.MID}, m.Data...)
	return append(b, Checksum(b))
}

// ErrChecksum is returned for a damaged message.
var ErrChecksum = errors.New("j1587: bad checksum")

// Decode checks a message received with its checksum.
func Decode(b []byte) (Message, error) {
	if len(b) < 2 {
		return Message{}, errors.New("j1587: message too short")
	}
	if Checksum(b) != 0 {
		return Message{}, ErrChecksum
	}
	return Message{MID: b[0], Data: append([]byte(nil), b[1:len(b)-1]...)}, nil
}

// Param is one parameter of a message. Page 2 parameters (sent after PID
// 255) are numbered 256-511.
type Param struct {
	PID  int
	Data []byte // without the count byte of variable-length parameters
}

// Split splits the data of a message into parameters. The length of a
// parameter follows from its number: PIDs 0-127 carry one byte, 128-191
// two, 192-253 a count byte and that many bytes, 254 the rest of the
// message; the same holds on page 2. ok is false when the message ends
// inside a parameter or uses page 3; the parameters before stay valid.
func Split(data []byte) (out []Param, ok bool) {
	for i := 0; i < len(data); {
		pid := int(data[i])
		i++
		if pid == PIDPage2 {
			if i >= len(data) {
				return out, false
			}
			pid = 256 + int(data[i])
			i++
		}
		n := 0
		switch low := pid & 0xFF; {
		case low == 255:
			return out, false
		case low == 254:
			return append(out, Param{PID: pid, Data: data[i:]}), true
		case low >= 192:
			if i >= len(data) {
				return out, false
			}
			n = int(data[i])
			i++
		case low >= 128:
			n = 2
		default:
			n = 1
		}
		if i+n > len(data) {
			return out, false
		}
		out = append(out, Param{PID: pid, Data: data[i : i+n]})
		i += n
	}
	return out, true
}

// AppendParam adds a parameter to message data, with the page 2 prefix
// and the count byte where the number calls for them.
func AppendParam(b []byte, pid int, data []byte) []byte {
	if pid >= 256 {
		b = append(b, PIDPage2)
	}
	low := pid & 0xFF
	b = append(b, byte(low))
	if low >= 192 && low < 254 {
		b = append(b, byte(len(data)))
	}
	return append(b, data...)
}

// RequestAll asks every unit for a parameter (PID 0, page 2: PID 256).
func RequestAll(pid int) []byte {
	if pid >= 256 {
		return []byte{PIDPage2, 0, byte(pid)}
	}
	return []byte{PIDRequest, byte(pid)}
}

// RequestFrom asks one unit for a parameter (PID 128, page 2: PID 384).
func RequestFrom(pid int, mid byte) []byte {
	if pid >= 256 {
		return []byte{PIDPage2, 128, byte(pid), mid}
	}
	return []byte{PIDRequestFrom, byte(pid), mid}
}

// ClearAll asks a unit to clear the counts of all its diagnostic codes
// (PID 195, request type 10). The code it names is ignored.
func ClearAll(mid byte) []byte {
	return []byte{PIDDiagRequest, 3, mid, 0, 0x80}
}

// Code is one diagnostic code: which parameter (PID, 0-511) or subsystem
// (SID, its meaning depends on the unit) of the sending unit fails, and
// how (failure mode identifier, FMI 0-15).
type Code struct {
	SID    bool
	ID     int
	FMI    byte
	Active bool
	Count  int // occurrence count, -1 when the unit does not send it
}

// String gives the usual notation, "PID 100 FMI 1" or "SID 254 FMI 12".
func (c Code) String() string {
	if c.SID {
		return fmt.Sprintf("SID %d FMI %d", c.ID, c.FMI)
	}
	return fmt.Sprintf("PID %d FMI %d", c.ID, c.FMI)
}

// ParseCodes decodes the data of PID 194: per code the PID or SID, a code
// character (bit 8: an occurrence count follows, bit 7: inactive, bit 6:
// standard code, else a page 2 PID, bit 5: SID, bits 4-1: FMI) and the
// optional count. No data means no codes.
func ParseCodes(data []byte) []Code {
	var out []Code
	for i := 0; i+1 < len(data); {
		a, b := data[i], data[i+1]
		i += 2
		c := Code{ID: int(a), FMI: b & 0x0F, Active: b&0x40 == 0, Count: -1}
		if b&0x20 == 0 {
			c.ID += 256
		} else {
			c.SID = b&0x10 != 0
		}
		if b&0x80 != 0 {
			if i >= len(data) {
				return out
			}
			c.Count = int(data[i])
			i++
		}
		out = append(out, c)
	}
	return out
}

// EncodeCodes builds the data of PID 194 (used by the simulator).
func EncodeCodes(codes []Code) []byte {
	var out []byte
	for _, c := range codes {
		b := c.FMI & 0x0F
		if c.ID < 256 || c.SID {
			b |= 0x20
		}
		if c.SID {
			b |= 0x10
		}
		if !c.Active {
			b |= 0x40
		}
		if c.Count >= 0 {
			b |= 0x80
		}
		out = append(out, byte(c.ID), b)
		if c.Count >= 0 {
			out = append(out, byte(c.Count))
		}
	}
	return out
}

// Sections puts together parameters sent in sections (PID 192 or 448):
// each section carries the PID, the last and the current section number
// (upper and lower nibble), the first one also the total length.
type Sections struct {
	parts map[sectionKey]*sectionBuf
}

type sectionKey struct {
	mid byte
	pid int
}

type sectionBuf struct {
	total, last, next int
	data              []byte
	at                time.Time
}

// Add takes the data of one section from a unit and returns the whole
// parameter once its last section has come. Sections out of order, or
// more than 5 s apart, are dropped.
func (s *Sections) Add(mid byte, page2 bool, data []byte, now time.Time) (Param, bool) {
	if len(data) < 2 {
		return Param{}, false
	}
	if s.parts == nil {
		s.parts = map[sectionKey]*sectionBuf{}
	}
	pid := int(data[0])
	if page2 {
		pid += 256
	}
	last, cur := int(data[1]>>4), int(data[1]&0x0F)
	k := sectionKey{mid, pid}
	b := s.parts[k]
	if cur == 0 {
		if len(data) < 3 {
			return Param{}, false
		}
		b = &sectionBuf{total: int(data[2]), last: last, next: 1, data: append([]byte(nil), data[3:]...), at: now}
		s.parts[k] = b
	} else {
		if b == nil || b.next != cur || b.last != last || now.Sub(b.at) > 5*time.Second {
			delete(s.parts, k)
			return Param{}, false
		}
		b.data = append(b.data, data[2:]...)
		b.next++
		b.at = now
	}
	if cur < last {
		return Param{}, false
	}
	delete(s.parts, k)
	if len(b.data) > b.total {
		b.data = b.data[:b.total]
	}
	return Param{PID: pid, Data: b.data}, true
}

// Sectioned splits a parameter too long for one message into the data of
// PID 192 (448 on page 2) messages: 14 bytes in the first section, which
// also carries the total length, 15 in the others, at most 16 sections.
func Sectioned(pid int, data []byte) [][]byte {
	ms := PIDMultisection
	if pid >= 256 {
		ms = PIDMultisection2
	}
	first := min(14, len(data))
	chunks := [][]byte{data[:first]}
	for rest := data[first:]; len(rest) > 0 && len(chunks) < 16; {
		n := min(15, len(rest))
		chunks = append(chunks, rest[:n])
		rest = rest[n:]
	}
	last := len(chunks) - 1
	out := make([][]byte, 0, len(chunks))
	for i, c := range chunks {
		body := []byte{byte(pid), byte(last<<4 | i)}
		if i == 0 {
			body = append(body, byte(len(data)))
		}
		out = append(out, AppendParam(nil, ms, append(body, c...)))
	}
	return out
}
