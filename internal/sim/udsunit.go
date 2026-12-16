package sim

import (
	"encoding/binary"
	"sync"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
)

// UDSUnit is a simple UDS control unit of the chassis or body (ABS,
// airbag, instruments): it identifies itself, keeps trouble codes and
// clears them. The system scan finds such units.
type UDSUnit struct {
	mu       sync.Mutex
	dids     map[uint16][]byte
	codes    []udsCode
	session  byte
	Requests int // requests handled (tests)
}

type udsCode struct {
	code   [3]byte
	status byte
}

// NewUDSUnit builds a unit with its system name (DID F197), spare part
// number (F187) and supplier (F18A).
func NewUDSUnit(name, part, supplier string) *UDSUnit {
	return &UDSUnit{session: 0x01, dids: map[uint16][]byte{
		0xF197: []byte(name), 0xF187: []byte(part), 0xF18A: []byte(supplier),
		0xF189: []byte("0042"), 0xF191: []byte("H03"),
	}}
}

// Store adds a stored code (SAE form such as C0031) with its UDS status
// byte and failure type byte.
func (u *UDSUnit) Store(code string, ftb, status byte) *UDSUnit {
	hi, lo, err := dtc.ParseSAE(code)
	if err != nil {
		panic(err)
	}
	u.mu.Lock()
	u.codes = append(u.codes, udsCode{[3]byte{hi, lo, ftb}, status})
	u.mu.Unlock()
	return u
}

// Codes is the number of stored codes.
func (u *UDSUnit) Codes() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.codes)
}

// Handle implements App.
func (u *UDSUnit) Handle(req []byte, t Transport, functional bool) [][]byte {
	if len(req) == 0 || functional {
		// Body units do not take part in OBD-II requests.
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.Requests++
	sid := req[0]
	switch sid {
	case 0x10:
		if len(req) < 2 {
			return nrc(sid, 0x13)
		}
		u.session = req[1] & 0x7F
		if req[1]&0x80 != 0 {
			return nil
		}
		return [][]byte{{0x50, req[1], 0x00, 0x32, 0x01, 0xF4}}
	case 0x11:
		if len(req) < 2 {
			return nrc(sid, 0x13)
		}
		u.session = 0x01
		return [][]byte{{0x51, req[1]}}
	case 0x3E:
		if len(req) >= 2 && req[1]&0x80 != 0 {
			return nil
		}
		return [][]byte{{0x7E, 0x00}}
	case 0x22:
		if len(req) < 3 || (len(req)-1)%2 != 0 {
			return nrc(sid, 0x13)
		}
		out := []byte{0x62}
		for i := 1; i+1 < len(req); i += 2 {
			v, ok := u.dids[binary.BigEndian.Uint16(req[i:])]
			if !ok {
				return nrc(sid, 0x31)
			}
			out = append(out, req[i], req[i+1])
			out = append(out, v...)
		}
		return [][]byte{out}
	case 0x19:
		if len(req) < 2 {
			return nrc(sid, 0x13)
		}
		switch req[1] {
		case 0x03:
			out := []byte{0x59, 0x03}
			for _, c := range u.codes {
				out = append(out, c.code[0], c.code[1], c.code[2], 0x01)
			}
			return [][]byte{out}
		case 0x04, 0x06:
			return u.codeRecord(req)
		}
		if len(req) < 3 {
			return nrc(sid, 0x13)
		}
		mask := req[2]
		switch req[1] {
		case 0x01:
			n := 0
			for _, c := range u.codes {
				if c.status&mask != 0 {
					n++
				}
			}
			return [][]byte{{0x59, 0x01, 0xFF, 0x01, byte(n >> 8), byte(n)}}
		case 0x02:
			out := []byte{0x59, 0x02, 0xFF}
			for _, c := range u.codes {
				if c.status&mask != 0 {
					out = append(out, c.code[0], c.code[1], c.code[2], c.status)
				}
			}
			return [][]byte{out}
		}
		return nrc(sid, 0x12)
	case 0x14:
		u.codes = nil
		return [][]byte{{0x54}}
	}
	return nrc(sid, 0x11)
}

// unitSnapshot is what a chassis unit stored when it set a code: the
// vehicle speed and the supply voltage.
var unitSnapshot = []byte{0x01, 0x02, 0xF4, 0x0D, 0x36, 0xF4, 0x42, 0x37, 0x14}

// codeRecord answers a snapshot (19 04) or extended data (19 06) request
// for record 01 or all records. Called with u.mu held.
func (u *UDSUnit) codeRecord(req []byte) [][]byte {
	if len(req) < 6 {
		return nrc(0x19, 0x13)
	}
	for _, c := range u.codes {
		if c.code != [3]byte{req[2], req[3], req[4]} {
			continue
		}
		if req[5] != 0x01 && req[5] != 0xFF {
			return nrc(0x19, 0x31)
		}
		out := []byte{0x59, req[1], c.code[0], c.code[1], c.code[2], c.status}
		if req[1] == 0x04 {
			return [][]byte{append(out, unitSnapshot...)}
		}
		return [][]byte{append(out, 0x01, 0x02)} // record 01: seen twice
	}
	return nrc(0x19, 0x31)
}
