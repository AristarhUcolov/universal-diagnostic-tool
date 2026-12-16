package obd

import (
	"context"
	"fmt"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
)

// OBD on UDS (SAE J1979-2, ISO 15765-4:2021): the same data as classic
// OBD-II, asked with UDS services on the same CAN identifiers. A car
// speaks one of the two, never both; the US requires J1979-2 from model
// year 2027. The PID and info type decoders are shared:
//
//	01 PID xx      -> 22 F4 xx        (62 F4 xx + the data of 41 xx)
//	06 MID xx      -> 22 F6 xx        (not read yet)
//	09 info xx     -> 22 F8 xx        (62 F8 xx + the data of 49 xx)
//	03 / 07        -> 19 42 33 08/04 FF (WWH-OBD codes, 3 bytes each)
//	0A permanent   -> 19 55 33
//	04 clear       -> 14 FF FF 33     (the emission group)
//	02 freeze frame-> 19 04 DTC 00    (the first, OBD snapshot)

// DID prefixes of the J1979 services.
const (
	didPID  = 0xF4
	didMID  = 0xF6
	didInfo = 0xF8
)

// udsGroup is the functional group of the emission-related codes.
const udsGroup = 0x33

// maxDIDs is how many identifiers go into one request.
const maxDIDs = 3

// didRequest builds a ReadDataByIdentifier request for ids under prefix.
func didRequest(prefix byte, ids ...byte) []byte {
	out := []byte{0x22}
	for _, id := range ids {
		out = append(out, prefix, id)
	}
	return out
}

// ParseDIDs splits a "62 F4 pid data F4 pid data..." answer into its
// PIDs; the PID sizes tell where each one ends.
func ParseDIDs(data []byte, prefix byte, into map[byte][]byte) {
	if len(data) < 3 || data[0] != 0x62 {
		return
	}
	for i := 1; i+1 < len(data); {
		if data[i] != prefix {
			return
		}
		pid := data[i+1]
		i += 2
		n := PIDSize(pid)
		if n == 0 || i+n > len(data) {
			return
		}
		into[pid] = append([]byte(nil), data[i:i+n]...)
		i += n
	}
}

// stripCount removes the leading record count that some units keep in
// front of info type data (as in classic OBD): data of n records of
// size recLen preceded by the byte n.
func stripCount(data []byte, recLen int) []byte {
	if recLen > 0 && len(data)%recLen == 1 && int(data[0]) == len(data)/recLen {
		return data[1:]
	}
	return data
}

// ParseWWHDTCs reads the codes of a 59 42 (by mask) or 59 55 (permanent)
// answer. Each 59 42 record is severity, code (3 bytes), status; a 59 55
// record has no severity.
func ParseWWHDTCs(data []byte) []dtc.DTC {
	var head, rec int
	switch {
	case len(data) >= 6 && data[0] == 0x59 && data[1] == 0x42:
		head, rec = 6, 5 // 59 42 group statusAvail severityAvail format
	case len(data) >= 5 && data[0] == 0x59 && data[1] == 0x55:
		head, rec = 5, 4 // 59 55 group statusAvail format
	default:
		return nil
	}
	var out []dtc.DTC
	for i := head; i+rec <= len(data); i += rec {
		r := data[i : i+rec]
		if rec == 5 {
			r = r[1:] // severity
		}
		if r[0] == 0 && r[1] == 0 {
			continue
		}
		d := dtc.DTC{Code: dtc.SAE(r[0], r[1]), Protocol: "OBD on UDS", Raw: hexutil.Format(r[:3])}
		dtc.ApplyUDSStatus(&d, r[3])
		if r[2] != 0 {
			d.Detail = dtc.FailureType(r[2])
		}
		out = append(out, d)
	}
	return out
}

// readDTCsUDS reads the codes for a classic mode: 03 confirmed, 07
// pending, 0A permanent.
func (c *Client) readDTCsUDS(ctx context.Context, mode byte) ([]dtc.DTC, error) {
	var req []byte
	switch mode {
	case 0x03:
		req = []byte{0x19, 0x42, udsGroup, 0x08, 0xFF}
	case 0x07:
		req = []byte{0x19, 0x42, udsGroup, 0x04, 0xFF}
	case 0x0A:
		req = []byte{0x19, 0x55, udsGroup}
	default:
		return nil, fmt.Errorf("obd: no OBD-on-UDS request for mode %02X", mode)
	}
	msgs, err := c.Query(ctx, req)
	if err != nil {
		return nil, err
	}
	var out []dtc.DTC
	for _, m := range msgs {
		for _, d := range ParseWWHDTCs(m.Data) {
			d.Source = fmt.Sprintf("%X", m.Src)
			switch mode {
			case 0x07:
				d.Pending = true
				d.Flags = appendFlag(d.Flags, dtc.FlagPending)
			case 0x0A:
				d.Permanent = true
				d.Flags = appendFlag(d.Flags, dtc.FlagPermanent)
			default:
				d.Confirmed = true
				d.Flags = appendFlag(d.Flags, dtc.FlagConfirmed)
			}
			out = append(out, d)
		}
	}
	return out, nil
}

func appendFlag(flags []string, f string) []string {
	for _, x := range flags {
		if x == f {
			return flags
		}
	}
	return append(flags, f)
}

// NewUDSHandler connects to a car that speaks OBD on UDS (J1979-2).
func NewUDSHandler(ctx context.Context, ch diag.Channel) (*Handler, error) {
	c := NewClient(ch)
	c.UDS = true
	return newHandler(ctx, c, "OBD-II on UDS (SAE J1979-2)")
}

// freezeFrameUDS reads the OBD snapshot (record 00) of the first
// confirmed or pending code: 59 04 DTC(3) status record count {DID data}.
func (h *Handler) freezeFrameUDS(ctx context.Context) ([]ecu.Value, error) {
	codes, err := h.c.readDTCsUDS(ctx, 0x03)
	if err != nil || len(codes) == 0 {
		codes, err = h.c.readDTCsUDS(ctx, 0x07)
	}
	if err != nil || len(codes) == 0 {
		return nil, nil
	}
	raw, err := hexutil.Parse(codes[0].Raw)
	if err != nil || len(raw) != 3 {
		return nil, nil
	}
	msgs, err := h.c.Query(ctx, []byte{0x19, 0x04, raw[0], raw[1], raw[2], 0x00})
	if err != nil {
		return nil, err
	}
	for _, m := range msgs {
		d := m.Data
		if len(d) < 8 || d[0] != 0x59 || d[1] != 0x04 {
			continue
		}
		out := []ecu.Value{{ID: "freeze.dtc", Text: dtc.SAE(d[2], d[3]), OK: true}}
		vals := map[byte][]byte{}
		// After the record number and the count, each DID is F4 pid data.
		body := append([]byte{0x62}, d[8:]...)
		ParseDIDs(body, didPID, vals)
		for _, pid := range sortedPIDs(vals) {
			def, ok := PIDs[pid]
			if !ok {
				continue
			}
			for _, vd := range def.Values {
				out = append(out, DecodeValue(ParamID(pid, vd.Key), pid, vd.Key, vals[pid]))
			}
		}
		return out, nil
	}
	return nil, nil
}

func sortedPIDs(m map[byte][]byte) []byte {
	var out []byte
	for p := 0; p < 256; p++ {
		if _, ok := m[byte(p)]; ok {
			out = append(out, byte(p))
		}
	}
	return out
}
