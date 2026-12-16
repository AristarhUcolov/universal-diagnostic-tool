package ecu

import (
	"context"
	"errors"
	"fmt"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/uds"
)

// udsCodes tells whether the unit's trouble codes are UDS ones, which may
// come with snapshots and extended data.
func (h *DefHandler) udsCodes() bool {
	if h.proto != "uds" {
		return false
	}
	return h.def == nil || h.def.DTC.Format == "" || h.def.DTC.Format == "uds"
}

// DTCDetail reads what a UDS unit stored with a code: the list of its
// snapshots (19 03), each snapshot (19 04) and the extended data (19 06).
// Only reading services are used.
func (h *DefHandler) DTCDetail(ctx context.Context, raw string) (*DTCDetail, error) {
	if !h.udsCodes() {
		return nil, errors.New("this control unit keeps no UDS snapshots")
	}
	code, err := hexutil.Parse(raw)
	if err != nil || len(code) != 3 {
		return nil, fmt.Errorf("a UDS trouble code is three bytes, not %q", raw)
	}
	key := [3]byte{code[0], code[1], code[2]}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := &DTCDetail{Code: dtc.SAE(code[0], code[1]), Raw: hexutil.Format(code), Snapshots: []SnapshotData{}}
	// A refusal (negative answer) means nothing is stored; a unit that
	// answers none of the requests is reported, not shown as empty.
	answered := false
	var lastErr error
	note := func(err error) {
		var neg *diag.NegativeResponse
		if err == nil || errors.As(err, &neg) {
			answered = true
		} else {
			lastErr = err
		}
	}

	// Which snapshots the unit keeps for the code. A unit that does not
	// list them is asked for all of them at once.
	records := []byte{0xFF}
	resp, err := h.request(ctx, []byte{0x19, 0x03})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	note(err)
	if err == nil {
		if ids, err := uds.ParseSnapshotIDs(resp); err == nil {
			records = records[:0]
			for _, id := range ids {
				if id.DTC == key {
					records = append(records, id.Record)
				}
			}
		}
	}
	for _, rec := range records {
		resp, err := h.request(ctx, []byte{0x19, 0x04, code[0], code[1], code[2], rec})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		note(err)
		if err != nil {
			continue
		}
		_, snaps, _ := uds.ParseSnapshot(resp, func(did uint16) int { return h.didSize(ctx, did) }, rec != 0xFF)
		for _, sn := range snaps {
			out.Snapshots = append(out.Snapshots, snapshotData(sn))
		}
	}

	resp, err = h.request(ctx, []byte{0x19, 0x06, code[0], code[1], code[2], 0xFF})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	note(err)
	if err == nil {
		if _, data, err := uds.ParseExtData(resp); err == nil && len(data) > 0 {
			out.Extended = hexutil.Format(data)
		}
	}
	if !answered && lastErr != nil {
		return nil, lastErr
	}
	return out, nil
}

// didSize is the data length of an identifier: from the standard tables,
// or else as long as the unit answers it now (22 DID). An identifier the
// unit refuses to read has size 0. Called with h.mu held.
func (h *DefHandler) didSize(ctx context.Context, did uint16) int {
	for _, d := range didDecoders {
		if n := d.DIDSize(did); n > 0 {
			return n
		}
	}
	if n, ok := h.didSizes[did]; ok {
		return n
	}
	resp, err := h.request(ctx, []byte{0x22, byte(did >> 8), byte(did)})
	n := 0
	if err == nil && len(resp) > 3 && resp[1] == byte(did>>8) && resp[2] == byte(did) {
		n = len(resp) - 3
	}
	var neg *diag.NegativeResponse
	if err == nil || errors.As(err, &neg) {
		// A clear answer is kept; a timeout is asked again next time.
		if h.didSizes == nil {
			h.didSizes = map[uint16]int{}
		}
		h.didSizes[did] = n
	}
	return n
}

func snapshotData(sn uds.Snapshot) SnapshotData {
	out := SnapshotData{Record: int(sn.Record), Items: []DetailItem{}}
	for _, d := range sn.DIDs {
		out.Items = append(out.Items, detailItems(d.DID, d.Data)...)
	}
	if len(sn.Rest) > 0 {
		out.Rest = hexutil.Format(sn.Rest)
	}
	return out
}

// detailItems decodes one identifier, or shows its bytes.
func detailItems(did uint16, data []byte) []DetailItem {
	for _, d := range didDecoders {
		if items := d.DecodeDID(did, data); len(items) > 0 {
			return items
		}
	}
	return []DetailItem{{DID: fmt.Sprintf("%04X", did), Name: didName(did),
		Value: Value{ID: fmt.Sprintf("did.%04X", did), Text: textOrHex(data), OK: true, Raw: hexutil.Format(data)}}}
}
