package uds

import (
	"encoding/binary"
	"fmt"
)

// SnapshotID names one snapshot a control unit keeps (19 03).
type SnapshotID struct {
	DTC    [3]byte
	Record byte
}

// ParseSnapshotIDs reads a 59 03 answer: the code (3 bytes) and the
// record number of each stored snapshot.
func ParseSnapshotIDs(resp []byte) ([]SnapshotID, error) {
	if len(resp) < 2 || resp[0] != 0x59 || resp[1] != 0x03 {
		return nil, fmt.Errorf("uds: unexpected snapshot list % X", resp)
	}
	var out []SnapshotID
	for i := 2; i+3 < len(resp); i += 4 {
		out = append(out, SnapshotID{DTC: [3]byte{resp[i], resp[i+1], resp[i+2]}, Record: resp[i+3]})
	}
	return out, nil
}

// DIDData is one data identifier of a snapshot with its bytes.
type DIDData struct {
	DID  uint16
	Data []byte
}

// Snapshot is one snapshot record: the values a control unit stored when
// it set a code.
type Snapshot struct {
	Record byte
	DIDs   []DIDData
	// Rest holds the bytes after an identifier of unknown length: the
	// answer does not tell where its data ends.
	Rest []byte
}

// ParseSnapshot reads a 59 04 answer: the code (3 bytes), its status,
// then for each record its number, the count of identifiers and each
// identifier with its data. The answer does not carry data lengths: size
// gives the length of an identifier, 0 when unknown. one tells that the
// answer holds a single record (it was asked by its number): then the data
// of its last identifier runs to the end even when its length is unknown;
// in an answer for all records (FF) the rest goes to Rest instead. A count
// of 0 means "not told" (more than 255): identifiers are read to the end.
func ParseSnapshot(resp []byte, size func(did uint16) int, one bool) (status byte, recs []Snapshot, err error) {
	if len(resp) < 6 || resp[0] != 0x59 || resp[1] != 0x04 {
		return 0, nil, fmt.Errorf("uds: unexpected snapshot answer % X", resp)
	}
	status = resp[5]
	i := 6
	for i+1 < len(resp) {
		r := Snapshot{Record: resp[i]}
		n := int(resp[i+1])
		i += 2
		for k := 0; n == 0 || k < n; k++ {
			if n == 0 && i >= len(resp) {
				break
			}
			if i+2 > len(resp) {
				recs = append(recs, r)
				return status, recs, fmt.Errorf("uds: snapshot record %02X ends early", r.Record)
			}
			did := binary.BigEndian.Uint16(resp[i:])
			i += 2
			l := 0
			if size != nil {
				l = size(did)
			}
			switch {
			case l > 0 && i+l <= len(resp):
			case l > 0:
				recs = append(recs, r)
				return status, recs, fmt.Errorf("uds: data of identifier %04X ends early", did)
			case one && k == n-1:
				l = len(resp) - i // the last identifier of the only record: its data is the rest
			default:
				r.Rest = append([]byte{byte(did >> 8), byte(did)}, resp[i:]...)
				return status, append(recs, r), nil
			}
			r.DIDs = append(r.DIDs, DIDData{DID: did, Data: append([]byte(nil), resp[i:i+l]...)})
			i += l
		}
		recs = append(recs, r)
	}
	return status, recs, nil
}

// ParseExtData reads a 59 06 answer: the code (3 bytes), its status and
// the extended data records, each a record number and data whose length
// the manufacturer chooses. The records are returned as they came.
func ParseExtData(resp []byte) (status byte, data []byte, err error) {
	if len(resp) < 6 || resp[0] != 0x59 || resp[1] != 0x06 {
		return 0, nil, fmt.Errorf("uds: unexpected extended data answer % X", resp)
	}
	return resp[5], append([]byte(nil), resp[6:]...), nil
}
