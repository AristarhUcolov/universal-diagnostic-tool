package vehicle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/can"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/isotp"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
)

// The system scan looks for the control units a connection does not find
// by itself: chassis and body units (ABS, airbag, instruments…) take no
// part in OBD-II. It sends TesterPresent (3E 00) to the usual diagnostic
// addresses of the CAN bus; the request changes nothing in a control
// unit, it is what tools send to keep a diagnostic session open. A unit
// that answers, even with a refusal, is there; it is added when it lets
// its trouble codes be read (UDS or KWP2000 on CAN).

// ScanUnit is a control unit the scan found.
type ScanUnit struct {
	Tx    string    `json:"tx"` // request identifier
	Rx    string    `json:"rx"` // answer identifier
	Usual i18n.Text `json:"usual,omitempty"`
	Name  string    `json:"name,omitempty"`  // what the unit calls itself (UDS F197)
	Proto string    `json:"proto,omitempty"` // uds, kwp2000; empty: no trouble code service
	ECU   string    `json:"ecu,omitempty"`   // id in the session
	New   bool      `json:"new"`             // added by this scan
}

// Scan errors.
var (
	ErrScanNoCAN     = errors.New("the system scan needs a CAN adapter: PCAN, Kvaser, SLCAN, SocketCAN or the simulator")
	ErrScanMonitor   = errors.New("the CAN monitor only listens; connect with a diagnostic profile to scan")
	ErrScanJ1939     = errors.New("on J1939 the units announce themselves; the scan is for cars")
	ErrScanBusy      = errors.New("a scan is already running")
	scanTesterAnswer = 120 * time.Millisecond
)

// scanTarget is one address pair to try.
type scanTarget struct {
	tx, rx uint32
	ext    bool
	usual  i18n.Text
}

func pair(tx, rx uint32, en, ru string) scanTarget {
	return scanTarget{tx: tx, rx: rx, usual: i18n.T(en, ru)}
}

// scanTargets11 are the 11-bit request identifiers tried, each with the
// answer identifier of the scheme its makers use. One identifier can
// mean different units on different makes; what a unit really is comes
// from its own identification.
var scanTargets11 = []scanTarget{
	// ISO 15765-4: the emission-related units answer at request + 8.
	pair(0x7E0, 0x7E8, "Engine", "Двигатель"),
	pair(0x7E1, 0x7E9, "Transmission", "Коробка передач"),
	pair(0x7E2, 0x7EA, "Emission-related unit", "Блок, влияющий на токсичность"),
	pair(0x7E3, 0x7EB, "Emission-related unit", "Блок, влияющий на токсичность"),
	pair(0x7E4, 0x7EC, "Emission-related unit", "Блок, влияющий на токсичность"),
	pair(0x7E5, 0x7ED, "Emission-related unit", "Блок, влияющий на токсичность"),
	pair(0x7E6, 0x7EE, "Emission-related unit", "Блок, влияющий на токсичность"),
	pair(0x7E7, 0x7EF, "Emission-related unit", "Блок, влияющий на токсичность"),
	// Toyota, Lexus, Subaru: request + 8.
	pair(0x7B0, 0x7B8, "ABS / stability control (Toyota, Subaru)", "АБС / система стабилизации (Toyota, Subaru)"),
	pair(0x780, 0x788, "Airbag (Toyota)", "Подушки безопасности (Toyota)"),
	pair(0x7C0, 0x7C8, "Instrument cluster (Toyota)", "Панель приборов (Toyota)"),
	// Hyundai, Kia: request + 8.
	pair(0x7D1, 0x7D9, "ABS / ESC (Hyundai, Kia)", "АБС / ESC (Hyundai, Kia)"),
	pair(0x7D2, 0x7DA, "Airbag (Hyundai, Kia)", "Подушки безопасности (Hyundai, Kia)"),
	pair(0x7D4, 0x7DC, "Electric power steering (Hyundai, Kia)", "Электроусилитель руля (Hyundai, Kia)"),
	pair(0x7C6, 0x7CE, "Instrument cluster (Hyundai, Kia)", "Панель приборов (Hyundai, Kia)"),
	// Ford, Mazda: request + 8.
	pair(0x760, 0x768, "ABS (Ford, Mazda)", "АБС (Ford, Mazda)"),
	pair(0x737, 0x73F, "Airbag (Ford, Mazda)", "Подушки безопасности (Ford, Mazda)"),
	pair(0x720, 0x728, "Instrument cluster (Ford, Mazda)", "Панель приборов (Ford, Mazda)"),
	pair(0x726, 0x72E, "Body control (Ford, Mazda)", "Блок кузовной электроники (Ford, Mazda)"),
	pair(0x730, 0x738, "Power steering (Ford, Mazda)", "Усилитель руля (Ford, Mazda)"),
	pair(0x733, 0x73B, "Climate control (Ford)", "Климат-контроль (Ford)"),
	pair(0x736, 0x73E, "Parking aid (Ford)", "Парктроник (Ford)"),
	pair(0x764, 0x76C, "Cruise control radar (Ford)", "Радар круиз-контроля (Ford)"),
	// Volkswagen, Audi, Skoda, SEAT (UDS units): request + 0x6A.
	pair(0x710, 0x77A, "Gateway (VW group)", "Шлюз (концерн VW)"),
	pair(0x713, 0x77D, "Brakes (VW group)", "Тормоза (концерн VW)"),
	pair(0x714, 0x77E, "Instruments (VW group)", "Панель приборов (концерн VW)"),
	pair(0x715, 0x77F, "Airbag (VW group)", "Подушки безопасности (концерн VW)"),
	pair(0x712, 0x77C, "Steering assist (VW group)", "Усилитель руля (концерн VW)"),
	pair(0x70E, 0x778, "Central electrics (VW group)", "Центральная электрика (концерн VW)"),
	pair(0x70C, 0x776, "Steering column electronics (VW group)", "Электроника рулевой колонки (концерн VW)"),
	pair(0x746, 0x7B0, "Climate control (VW group)", "Климат-контроль (концерн VW)"),
	pair(0x757, 0x7C1, "Adaptive cruise control (VW group)", "Адаптивный круиз-контроль (концерн VW)"),
	pair(0x773, 0x7DD, "Infotainment (VW group)", "Мультимедиа (концерн VW)"),
	// Nissan, Renault, Dacia, Lada on Renault platforms: request + 0x20.
	pair(0x740, 0x760, "ABS (Nissan, Renault)", "АБС (Nissan, Renault)"),
	pair(0x743, 0x763, "Instrument cluster (Nissan, Renault)", "Панель приборов (Nissan, Renault)"),
	pair(0x745, 0x765, "Body control (Nissan, Renault)", "Блок кузовной электроники (Nissan, Renault)"),
	pair(0x752, 0x772, "Airbag (Nissan, Renault)", "Подушки безопасности (Nissan, Renault)"),
}

// usual29 names the 29-bit target addresses ISO 15765-4 gives a role.
var usual29 = map[byte]i18n.Text{
	0x10: i18n.T("Engine", "Двигатель"),
	0x18: i18n.T("Transmission", "Коробка передач"),
}

// scanMu keeps two scans of a session apart.
var scanMu sync.Mutex

// Scan looks for more control units on the CAN bus and adds the ones
// whose trouble codes can be read. It returns every unit that answered.
func (s *Session) Scan(ctx context.Context, progress func(done, total int)) ([]ScanUnit, error) {
	if s.mux == nil {
		return nil, ErrScanNoCAN
	}
	switch s.Config.Profile {
	case ProfileMonitor:
		return nil, ErrScanMonitor
	case ProfileJ1939:
		return nil, ErrScanJ1939
	}
	if !scanMu.TryLock() {
		return nil, ErrScanBusy
	}
	defer scanMu.Unlock()
	if progress == nil {
		progress = func(int, int) {}
	}
	s.Touch()
	journal.Infof(s.log, "app", "system scan: %d 11-bit addresses and the 29-bit range", len(scanTargets11))

	total := len(scanTargets11) + 1
	var found []ScanUnit
	for i, t := range scanTargets11 {
		if err := ctx.Err(); err != nil {
			return found, err
		}
		progress(i, total)
		if u, ok := s.scanOne(ctx, t); ok {
			found = append(found, u)
		}
	}
	progress(len(scanTargets11), total)
	for _, ta := range s.sweep29(ctx) {
		t := scanTarget{tx: 0x18DA00F1 | uint32(ta)<<8, rx: 0x18DAF100 | uint32(ta), ext: true, usual: usual29[ta]}
		if u, ok := s.scanOne(ctx, t); ok {
			found = append(found, u)
		}
	}
	progress(total, total)
	added := 0
	for _, u := range found {
		if u.New {
			added++
		}
	}
	journal.Infof(s.log, "app", "system scan: %d units answered, %d added", len(found), added)
	return found, nil
}

// known returns the id of a unit of the session that already talks to tx.
func (s *Session) known(tx uint32) string {
	want := fmt.Sprintf("%X", tx)
	for _, e := range s.ECUs() {
		if _, ok := e.Handler().(*ecu.DefHandler); ok && e.Desc.Address == want {
			return e.ID
		}
	}
	return ""
}

// scanOne asks one address and, when a unit answers, finds out what it
// speaks and adds it.
func (s *Session) scanOne(ctx context.Context, t scanTarget) (ScanUnit, bool) {
	u := ScanUnit{Tx: fmt.Sprintf("%X", t.tx), Rx: fmt.Sprintf("%X", t.rx), Usual: t.usual}
	if id := s.known(t.tx); id != "" {
		u.ECU, u.Proto = id, "known"
		return u, true
	}
	cfg := isotp.DefaultConfig(t.tx, t.rx)
	cfg.Ext, cfg.FD, cfg.Bitrate = t.ext, s.Config.CANFD, s.canBitrate
	conn := isotp.New(s.mux, cfg, s.log)
	probe := diag.Timing{P2: scanTesterAnswer, P2Ext: 2 * time.Second}
	if _, err := diag.Request(ctx, conn, []byte{0x3E, 0x00}, probe); err != nil && !isNRC(err) {
		conn.Close()
		return u, false
	}
	// The trouble code services tell UDS from KWP2000 on CAN.
	quick := diag.Timing{P2: 300 * time.Millisecond, P2Ext: 3 * time.Second}
	if _, err := diag.Request(ctx, conn, []byte{0x19, 0x01, 0xFF}, quick); err == nil || (isNRC(err) && !diag.IsNRC(err, diag.NRCServiceNotSupported)) {
		u.Proto = "uds"
	} else if _, err := diag.Request(ctx, conn, []byte{0x18, 0x00, 0xFF, 0x00}, quick); err == nil || (isNRC(err) && !diag.IsNRC(err, diag.NRCServiceNotSupported)) {
		u.Proto = "kwp2000"
	}
	if u.Proto == "" {
		// It answers, but has no trouble codes to read (an OBD-only unit).
		conn.Close()
		return u, true
	}
	if data, err := diag.Request(ctx, conn, []byte{0x22, 0xF1, 0x97}, quick); err == nil && len(data) > 3 {
		u.Name = printable(data[3:])
	}
	name := u.Name
	if name == "" {
		name = fmt.Sprintf("%s %s", map[string]string{"uds": "UDS", "kwp2000": "KWP2000"}[u.Proto], u.Tx)
	}
	h := ecu.NewDefHandler(conn, nil, u.Proto, name)
	h.SetRole(t.usual)
	h.SetNotes(i18n.T(
		fmt.Sprintf("Found by the system scan at %s/%s.", u.Tx, u.Rx),
		fmt.Sprintf("Найден при сканировании системы по адресу %s/%s.", u.Tx, u.Rx)))
	u.ECU, u.New = s.addECU(h).ID, true
	return u, true
}

// sweep29 asks every 29-bit target address (ISO 15765-4 normal fixed
// addressing, tester 0xF1) at once and returns the ones that answered.
func (s *Session) sweep29(ctx context.Context) []byte {
	sub := s.mux.Subscribe(func(f *can.Frame) bool {
		return !f.Echo && f.Ext && f.ID&0xFFFFFF00 == 0x18DAF100
	}, 512)
	defer sub.Close()
	got := map[byte]bool{}
	var order []byte
	read := func(wait time.Duration) {
		for {
			f, err := sub.Recv(ctx, wait)
			if err != nil {
				return
			}
			p := f.Payload()
			ok := (len(p) >= 2 && p[0] == 0x02 && p[1] == 0x7E) || (len(p) >= 3 && p[0] == 0x03 && p[1] == 0x7F && p[2] == 0x3E)
			if ta := byte(f.ID); ok && !got[ta] {
				got[ta] = true
				order = append(order, ta)
			}
		}
	}
	for ta := 0; ta < 256; ta++ {
		if ta == 0xF1 {
			continue
		}
		f := can.NewFrame(0x18DA00F1|uint32(ta)<<8, true, []byte{0x02, 0x3E, 0x00, 0, 0, 0, 0, 0})
		if err := s.mux.Send(ctx, f); err != nil {
			journal.Warnf(s.log, "app", "system scan, 29-bit: %v", err)
			return nil
		}
		// A short pause keeps the bus load low and collects early answers.
		read(3 * time.Millisecond)
	}
	read(300 * time.Millisecond)
	return order
}

// printable keeps the readable part of an identification string.
func printable(b []byte) string {
	s := strings.TrimFunc(string(b), func(r rune) bool { return r == 0 || unicode.IsSpace(r) || r == 0xFF })
	for _, r := range s {
		if r < 0x20 || r > 0x7E {
			return ""
		}
	}
	return s
}
