package obd

import (
	"fmt"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
)

// obdDIDs decodes the OBD identifiers F400-F4FF: in SAE J1979-2 and
// ISO 27145 each mode 01 PID is the data identifier F4 followed by the
// PID. Control units often store them in their snapshots.
type obdDIDs struct{}

func (obdDIDs) DIDSize(did uint16) int {
	if did>>8 != 0xF4 {
		return 0
	}
	return PIDSize(byte(did))
}

func (obdDIDs) DecodeDID(did uint16, data []byte) []ecu.DetailItem {
	if did>>8 != 0xF4 {
		return nil
	}
	pid := byte(did)
	def, ok := PIDs[pid]
	if !ok || len(data) < def.Bytes {
		return nil
	}
	out := make([]ecu.DetailItem, 0, len(def.Values))
	for _, vd := range def.Values {
		out = append(out, ecu.DetailItem{DID: fmt.Sprintf("%04X", did), Name: vd.Name, Unit: vd.Unit, Digits: vd.Digits,
			Value: DecodeValue(ParamID(pid, vd.Key), pid, vd.Key, data)})
	}
	return out
}

func init() { ecu.RegisterDIDDecoder(obdDIDs{}) }
