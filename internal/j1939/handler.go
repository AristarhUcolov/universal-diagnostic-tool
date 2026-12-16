package j1939

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/obd"
)

// Lamps is the lamp status of a DM1/DM2 message.
type Lamps struct {
	MIL, RedStop, AmberWarning, Protect bool
}

// DTC is one J1939 trouble code.
type DTC struct {
	SPN uint32
	FMI byte
	OC  byte // occurrence count
}

// ParseDM decodes a DM1 or DM2 message.
func ParseDM(data []byte) (Lamps, []DTC) {
	var l Lamps
	if len(data) < 2 {
		return l, nil
	}
	l.MIL = (data[0]>>6)&3 == 1
	l.RedStop = (data[0]>>4)&3 == 1
	l.AmberWarning = (data[0]>>2)&3 == 1
	l.Protect = data[0]&3 == 1
	var out []DTC
	for i := 2; i+3 < len(data); i += 4 {
		d := data[i : i+4]
		spn := uint32(d[0]) | uint32(d[1])<<8 | uint32(d[2]>>5)<<16
		fmi := d[2] & 0x1F
		if spn == 0 && fmi == 0 || spn == 0x7FFFF {
			continue
		}
		out = append(out, DTC{SPN: spn, FMI: fmi, OC: d[3] & 0x7F})
	}
	return l, out
}

// EncodeDM builds DM1/DM2 data (used by the simulator).
func EncodeDM(l Lamps, dtcs []DTC) []byte {
	lamp := func(on bool, shift uint) byte {
		if on {
			return 1 << shift
		}
		return 0
	}
	out := []byte{lamp(l.MIL, 6) | lamp(l.RedStop, 4) | lamp(l.AmberWarning, 2) | lamp(l.Protect, 0), 0xFF}
	if len(dtcs) == 0 {
		return append(out, 0, 0, 0, 0)
	}
	for _, d := range dtcs {
		out = append(out, byte(d.SPN), byte(d.SPN>>8), byte(d.SPN>>16)<<5|d.FMI&0x1F, d.OC&0x7F)
	}
	return out
}

// Handler presents a J1939 network as one ecu.Handler: values come from
// broadcast parameter groups, trouble codes from DM1/DM2 of every
// controller.
type Handler struct {
	link Link
	mu   sync.Mutex
	// latest keeps the newest message of each parameter group from each
	// source: on a real truck the same group (CCVS, for one) comes from
	// the engine, the cluster and the body controller, often with fields
	// "not available".
	latest map[uint32]map[byte]Message
	seen   map[byte]time.Time
	reqMu  sync.Mutex
	waits  []*waiter
	cancel context.CancelFunc
	done   chan struct{}
	params []ecu.Param
	notes  i18n.Text
}

type waiter struct {
	pgn  uint32
	ch   chan Message
	from byte
}

// NewHandler starts listening on the link.
func NewHandler(link Link) *Handler {
	ctx, cancel := context.WithCancel(context.Background())
	h := &Handler{link: link, latest: map[uint32]map[byte]Message{}, seen: map[byte]time.Time{}, cancel: cancel, done: make(chan struct{})}
	for i := range SPNs {
		s := &SPNs[i]
		kind := "num"
		if s.Bits < 8 {
			kind = "bool"
		}
		h.params = append(h.params, ecu.Param{ID: s.ParamID(), Name: s.Name, Unit: s.Unit, Group: s.Group,
			Min: s.Min, Max: s.Max, Kind: kind, Digits: digitsFor(s.Scale), Verified: true})
	}
	go h.listen(ctx)
	return h
}

func digitsFor(scale float64) int {
	switch {
	case scale >= 1:
		return 0
	case scale >= 0.1:
		return 1
	default:
		return 2
	}
}

func (h *Handler) listen(ctx context.Context) {
	defer close(h.done)
	for ctx.Err() == nil {
		m, err := h.link.Recv(ctx, 500*time.Millisecond)
		if err != nil {
			if errors.Is(err, ErrTimeout) {
				continue
			}
			if ctx.Err() != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		h.mu.Lock()
		if h.latest[m.PGN] == nil {
			h.latest[m.PGN] = map[byte]Message{}
		}
		h.latest[m.PGN][m.Src] = m
		h.seen[m.Src] = m.Time
		h.mu.Unlock()
		h.reqMu.Lock()
		for _, w := range h.waits {
			if w.pgn == m.PGN && (w.from == AddrGlobal || w.from == m.Src) {
				select {
				case w.ch <- m:
				default:
				}
			}
		}
		h.reqMu.Unlock()
	}
}

// collect requests a PGN and gathers answers for wait.
func (h *Handler) collect(ctx context.Context, pgn uint32, dst byte, wait time.Duration) []Message {
	w := &waiter{pgn: pgn, ch: make(chan Message, 64), from: dst}
	h.reqMu.Lock()
	h.waits = append(h.waits, w)
	h.reqMu.Unlock()
	defer func() {
		h.reqMu.Lock()
		for i, x := range h.waits {
			if x == w {
				h.waits = append(h.waits[:i], h.waits[i+1:]...)
				break
			}
		}
		h.reqMu.Unlock()
	}()
	if cl, ok := h.link.(interface {
		Request(context.Context, uint32, byte) error
	}); ok {
		_ = cl.Request(ctx, pgn, dst)
	} else {
		_ = h.link.Send(ctx, Message{PGN: PGNRequest, Priority: 6, Dst: dst, Data: []byte{byte(pgn), byte(pgn >> 8), byte(pgn >> 16)}})
	}
	var out []Message
	deadline := time.After(wait)
	for {
		select {
		case m := <-w.ch:
			out = append(out, m)
		case <-deadline:
			return out
		case <-ctx.Done():
			return out
		}
	}
}

// SetNotes adds a remark to the description, such as the limits of
// the adapter.
func (h *Handler) SetNotes(t i18n.Text) {
	h.mu.Lock()
	h.notes = t
	h.mu.Unlock()
}

func (h *Handler) Describe() ecu.Description {
	h.mu.Lock()
	var srcs []string
	for sa := range h.seen {
		srcs = append(srcs, fmt.Sprintf("0x%02X", sa))
	}
	notes := h.notes
	h.mu.Unlock()
	sort.Strings(srcs)
	return ecu.Description{ID: "j1939", Name: "SAE J1939 network", Protocol: h.link.Name(),
		Address: strings.Join(srcs, ", "), Status: "generic", Notes: notes,
		Capabilities: []string{ecu.CapDTC, ecu.CapClear, ecu.CapLive, ecu.CapRaw, ecu.CapReadiness, ecu.CapFreeze}}
}

// collectAll requests several parameter groups at once and waits for the
// answers to all of them together: every request costs the same wait.
func (h *Handler) collectAll(ctx context.Context, wait time.Duration, pgns ...uint32) map[uint32][]Message {
	out := make(map[uint32][]Message, len(pgns))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i, pgn := range pgns {
		wg.Add(1)
		go func(i int, pgn uint32) {
			defer wg.Done()
			// A little apart: some adapters drop requests sent back to
			// back, and a controller sends its multi-packet answers one
			// after another anyway.
			select {
			case <-time.After(time.Duration(i) * 40 * time.Millisecond):
			case <-ctx.Done():
				return
			}
			msgs := h.collect(ctx, pgn, AddrGlobal, wait)
			mu.Lock()
			out[pgn] = msgs
			mu.Unlock()
		}(i, pgn)
	}
	wg.Wait()
	return out
}

// newest keeps the newest message of each source, in the order the
// sources first answered: a controller may answer a request and
// broadcast the same group in one window.
func newest(msgs []Message) []Message {
	last := map[byte]int{}
	var out []Message
	for _, m := range msgs {
		if i, ok := last[m.Src]; ok {
			out[i] = m
			continue
		}
		last[m.Src] = len(out)
		out = append(out, m)
	}
	return out
}

func srcName(sa byte) string { return fmt.Sprintf("0x%02X %s", sa, SourceName(sa)) }

func (h *Handler) Identify(ctx context.Context) ([]ecu.InfoItem, error) {
	var items []ecu.InfoItem
	add := func(key string, name i18n.Text, v string) {
		if v = strings.TrimSpace(v); v != "" {
			items = append(items, ecu.InfoItem{Key: key, Name: name, Value: v})
		}
	}
	add("protocol", i18n.T("Protocol", "Протокол"), h.link.Name())
	h.mu.Lock()
	var srcs []byte
	for sa := range h.seen {
		srcs = append(srcs, sa)
	}
	h.mu.Unlock()
	sort.Slice(srcs, func(i, j int) bool { return srcs[i] < srcs[j] })
	var names []string
	for _, sa := range srcs {
		names = append(names, fmt.Sprintf("0x%02X %s", sa, SourceName(sa)))
	}
	add("controllers", i18n.T("Controllers seen on the bus", "Блоки на шине"), strings.Join(names, ", "))
	got := h.collectAll(ctx, 1500*time.Millisecond, PGNVIN, PGNComponentID, PGNSoftwareID, PGNDM5, PGNDM19, PGNDM21, PGNDM20)
	for _, m := range newest(got[PGNVIN]) {
		add(fmt.Sprintf("vin.%02X", m.Src), i18n.T("VIN ("+SourceName(m.Src)+")", "VIN ("+SourceName(m.Src)+")"), strings.TrimRight(hexutil.ASCII(m.Data), "*"))
	}
	for _, m := range newest(got[PGNComponentID]) {
		add(fmt.Sprintf("component.%02X", m.Src), i18n.T("Component ("+SourceName(m.Src)+")", "Компонент ("+SourceName(m.Src)+")"), strings.ReplaceAll(strings.TrimRight(hexutil.ASCII(m.Data), "*"), "*", " / "))
	}
	for _, m := range newest(got[PGNSoftwareID]) {
		if len(m.Data) > 1 {
			add(fmt.Sprintf("software.%02X", m.Src), i18n.T("Software ("+SourceName(m.Src)+")", "ПО ("+SourceName(m.Src)+")"), strings.ReplaceAll(strings.TrimRight(hexutil.ASCII(m.Data[1:]), "*"), "*", " / "))
		}
	}
	for _, m := range newest(got[PGNDM5]) {
		if r, ok := ParseDM5(m.Data); ok && r.Compliance != 0xFF && r.Compliance != 0 {
			add(fmt.Sprintf("obd.%02X", m.Src), i18n.T("OBD standard ("+SourceName(m.Src)+")", "Стандарт OBD ("+SourceName(m.Src)+")"), obd.Standard(r.Compliance))
		}
	}
	for _, m := range newest(got[PGNDM19]) {
		var cal, cvn []string
		for _, c := range ParseDM19(m.Data) {
			cal = append(cal, c.CalID)
			cvn = append(cvn, fmt.Sprintf("%08X", c.CVN))
		}
		add(fmt.Sprintf("calid.%02X", m.Src), i18n.T("Calibration ID ("+SourceName(m.Src)+")", "Калибровка ("+SourceName(m.Src)+")"), strings.Join(cal, ", "))
		add(fmt.Sprintf("cvn.%02X", m.Src), i18n.T("Calibration check number, CVN ("+SourceName(m.Src)+")", "Контрольное число калибровки, CVN ("+SourceName(m.Src)+")"), strings.Join(cvn, ", "))
	}
	for _, m := range newest(got[PGNDM21]) {
		r, ok := ParseDM21(m.Data)
		if !ok {
			continue
		}
		src := SourceName(m.Src)
		if r.DistanceMIL >= 0 {
			add(fmt.Sprintf("milkm.%02X", m.Src), i18n.T("Distance with the warning lamp on ("+src+")", "Пробег с горящей лампой ("+src+")"), fmt.Sprintf("%d km", r.DistanceMIL))
		}
		if r.DistanceClear >= 0 {
			add(fmt.Sprintf("clearkm.%02X", m.Src), i18n.T("Distance since the codes were cleared ("+src+")", "Пробег после сброса кодов ("+src+")"), fmt.Sprintf("%d km", r.DistanceClear))
		}
		if r.MinutesMIL >= 0 {
			add(fmt.Sprintf("milmin.%02X", m.Src), i18n.T("Engine time with the warning lamp on ("+src+")", "Работа двигателя с горящей лампой ("+src+")"), minutes(r.MinutesMIL))
		}
		if r.MinutesClear >= 0 {
			add(fmt.Sprintf("clearmin.%02X", m.Src), i18n.T("Engine time since the codes were cleared ("+src+")", "Работа двигателя после сброса кодов ("+src+")"), minutes(r.MinutesClear))
		}
	}
	for _, m := range newest(got[PGNDM20]) {
		p, ok := ParseDM20(m.Data)
		if !ok {
			continue
		}
		src := SourceName(m.Src)
		if p.IgnitionCycles >= 0 {
			add(fmt.Sprintf("ign.%02X", m.Src), i18n.T("Ignition cycles ("+src+")", "Циклы зажигания ("+src+")"), fmt.Sprint(p.IgnitionCycles))
		}
		if p.Conditions >= 0 {
			add(fmt.Sprintf("obdcond.%02X", m.Src), i18n.T("Drives meeting the OBD conditions ("+src+")", "Поездки с условиями OBD ("+src+")"), fmt.Sprint(p.Conditions))
		}
		for _, r := range p.Ratios {
			name := SPNName(r.SPN)
			ratio := "—"
			if r.Num >= 0 && r.Den > 0 {
				ratio = fmt.Sprintf("%d / %d (%.2f)", r.Num, r.Den, float64(r.Num)/float64(r.Den))
			} else if r.Num >= 0 && r.Den == 0 {
				ratio = fmt.Sprintf("%d / 0", r.Num)
			}
			items = append(items, ecu.InfoItem{Key: fmt.Sprintf("iumpr.%02X.%d", m.Src, r.SPN),
				Name:  i18n.T("Monitor performance: "+name.Get("en"), "Выполнение монитора: "+name.Get("ru")),
				Value: ratio})
		}
	}
	return items, nil
}

func (h *Handler) ReadDTC(ctx context.Context) ([]dtc.DTC, error) {
	// DM1 is broadcast once per second; requesting it gets an answer from
	// controllers without active faults too. DM6 (pending) and DM28
	// (permanent) come only from emission-related controllers.
	got := h.collectAll(ctx, 1500*time.Millisecond, PGNDM1, PGNDM2, PGNDM6, PGNDM28)
	var out []dtc.DTC
	at := map[string]int{}
	add := func(msgs []Message, kind string) {
		for _, m := range newest(msgs) {
			lamps, codes := ParseDM(m.Data)
			for _, c := range codes {
				key := fmt.Sprintf("%02X/%d/%d", m.Src, c.SPN, c.FMI)
				i, seen := at[key]
				if !seen {
					i = len(out)
					at[key] = i
					out = append(out, dtc.DTC{Code: fmt.Sprintf("SPN %d FMI %d", c.SPN, c.FMI), Raw: hexutil.Format(m.Data),
						Source: srcName(m.Src), Protocol: "J1939",
						Desc: SPNName(c.SPN), Detail: FMIName(c.FMI), Known: knownSPN(c.SPN),
						Extra: map[string]string{"spn": fmt.Sprint(c.SPN), "fmi": fmt.Sprint(c.FMI), "oc": fmt.Sprint(c.OC)}})
				}
				d := &out[i]
				flag := ""
				switch kind {
				case "active":
					d.Active, d.Confirmed, flag = true, true, dtc.FlagActive
					d.MIL = d.MIL || lamps.MIL || lamps.RedStop || lamps.AmberWarning
					if lamps.MIL {
						d.Flags = appendFlag(d.Flags, dtc.FlagMIL)
					}
				case "history":
					d.Confirmed, flag = true, dtc.FlagHistory
				case "pending":
					d.Pending, flag = true, dtc.FlagPending
				case "permanent":
					d.Permanent, d.Confirmed, flag = true, true, dtc.FlagPermanent
				}
				d.Flags = appendFlag(d.Flags, flag)
				if c.OC > 0 && d.Extra["oc"] == "0" {
					d.Extra["oc"] = fmt.Sprint(c.OC)
				}
			}
		}
	}
	add(got[PGNDM1], "active")
	add(got[PGNDM2], "history")
	add(got[PGNDM6], "pending")
	add(got[PGNDM28], "permanent")
	// A code that is active now is not also "stored, not present".
	for i := range out {
		if out[i].Active {
			out[i].Flags = dropFlag(out[i].Flags, dtc.FlagHistory)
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

func dropFlag(flags []string, f string) []string {
	out := flags[:0]
	for _, x := range flags {
		if x != f {
			out = append(out, x)
		}
	}
	return out
}

// Readiness reports the emission monitors of DM5. A monitor is supported
// when any controller supports it and complete only when every controller
// that supports it says so. The warning lamp comes from the newest DM1
// broadcasts.
func (h *Handler) Readiness(ctx context.Context) (bool, int, []ecu.Monitor, error) {
	msgs := newest(h.collect(ctx, PGNDM5, AddrGlobal, 1500*time.Millisecond))
	if len(msgs) == 0 {
		return false, 0, nil, fmt.Errorf("j1939: no controller reported its readiness (DM5); only vehicles certified to OBD (HD OBD, Euro VI) report it")
	}
	count := 0
	mons := []ecu.Monitor{}
	at := map[string]int{}
	for _, m := range msgs {
		r, ok := ParseDM5(m.Data)
		if !ok {
			continue
		}
		if r.Active > 0 {
			count += r.Active
		}
		for _, mon := range r.Monitors {
			if i, seen := at[mon.ID]; seen {
				mons[i].Complete = mons[i].Complete && mon.Complete
				continue
			}
			at[mon.ID] = len(mons)
			mons = append(mons, mon)
		}
	}
	mil := false
	h.mu.Lock()
	for _, m := range h.latest[PGNDM1] {
		if time.Since(m.Time) < 5*time.Second {
			if l, _ := ParseDM(m.Data); l.MIL {
				mil = true
			}
		}
	}
	h.mu.Unlock()
	return mil, count, mons, nil
}

// FreezeFrame reads DM4: for each stored frame the trouble code, then
// the standard values recorded with it.
func (h *Handler) FreezeFrame(ctx context.Context) ([]ecu.Value, error) {
	var out []ecu.Value
	for _, m := range newest(h.collect(ctx, PGNDM4, AddrGlobal, 1500*time.Millisecond)) {
		for _, f := range ParseDM4(m.Data) {
			code := fmt.Sprintf("SPN %d FMI %d", f.Code.SPN, f.Code.FMI)
			out = append(out, ecu.Value{ID: "freeze.dtc", Text: code + " · " + srcName(m.Src), OK: true})
			out = append(out, f.Values...)
		}
	}
	return out, nil
}

func minutes(n int) string {
	if n < 60 {
		return fmt.Sprintf("%d min", n)
	}
	return fmt.Sprintf("%d h %02d min", n/60, n%60)
}

// ClearDTC asks every controller to clear its active (DM11) and
// previously active (DM3) codes. Controllers may answer with an
// acknowledgement (PGN 59392); a refusal is reported. Most do not answer
// a global request at all, so reading the codes again is the real check.
func (h *Handler) ClearDTC(ctx context.Context) error {
	var refused []string
	for _, pgn := range []uint32{PGNDM11, PGNDM3} {
		w := &waiter{pgn: PGNAck, ch: make(chan Message, 64), from: AddrGlobal}
		h.reqMu.Lock()
		h.waits = append(h.waits, w)
		h.reqMu.Unlock()
		h.collect(ctx, pgn, AddrGlobal, 600*time.Millisecond)
		h.reqMu.Lock()
		for i, x := range h.waits {
			if x == w {
				h.waits = append(h.waits[:i], h.waits[i+1:]...)
				break
			}
		}
		h.reqMu.Unlock()
		for len(w.ch) > 0 {
			m := <-w.ch
			if len(m.Data) < 8 {
				continue
			}
			acked := uint32(m.Data[5]) | uint32(m.Data[6])<<8 | uint32(m.Data[7])<<16
			if acked == pgn && m.Data[0] != 0 {
				refused = append(refused, fmt.Sprintf("0x%02X %s", m.Src, SourceName(m.Src)))
			}
		}
	}
	if len(refused) > 0 {
		return fmt.Errorf("j1939: clearing refused by %s (usually: the engine runs or the fault is still present)", strings.Join(refused, ", "))
	}
	return nil
}

func (h *Handler) Params() []ecu.Param { return h.params }

func (h *Handler) Read(ctx context.Context, ids []string) ([]ecu.Value, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ecu.Value, 0, len(ids))
	for _, id := range ids {
		v := ecu.Value{ID: id}
		var n uint32
		if _, err := fmt.Sscanf(id, "j1939.spn%d", &n); err == nil {
			if s := SPNByNumber(n); s != nil {
				v.V, v.OK = h.best(s)
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// best returns the value of an SPN from the source that gives a valid
// one: the engine (0x00) first, otherwise the newest. h.mu is held.
func (h *Handler) best(s *SPN) (float64, bool) {
	var (
		val    float64
		found  bool
		engine bool
		at     time.Time
	)
	for src, m := range h.latest[s.PGN] {
		if time.Since(m.Time) >= 5*time.Second {
			continue
		}
		v, ok := s.Decode(m.Data)
		if !ok {
			continue
		}
		isEngine := src == 0x00
		if !found || (isEngine && !engine) || (isEngine == engine && m.Time.After(at)) {
			val, found, engine, at = v, true, isEngine, m.Time
		}
	}
	return val, found
}

func (h *Handler) Actuators() []ecu.Actuator { return nil }

func (h *Handler) Actuate(ctx context.Context, id, action string, value float64) (string, error) {
	return "", fmt.Errorf("J1939 output tests are not supported")
}

// Raw requests a PGN: the request is three bytes (PGN, most significant
// first), optionally followed by a destination address.
func (h *Handler) Raw(ctx context.Context, req []byte) ([]byte, error) {
	if len(req) < 3 {
		return nil, fmt.Errorf("enter a PGN as three bytes, e.g. 00 FE CA for DM1")
	}
	pgn := uint32(req[0])<<16 | uint32(req[1])<<8 | uint32(req[2])
	dst := byte(AddrGlobal)
	if len(req) > 3 {
		dst = req[3]
	}
	msgs := h.collect(ctx, pgn, dst, 1500*time.Millisecond)
	if len(msgs) == 0 {
		return nil, fmt.Errorf("no answer for PGN %d", pgn)
	}
	return msgs[0].Data, nil
}

// rawPGNs names the groups the terminal offers and other common ones.
var rawPGNs = map[uint32]i18n.Text{
	61444: i18n.T("electronic engine controller 1", "электронный регулятор двигателя 1"),
	64965: i18n.T("control unit identification", "идентификация блока"),
	65226: i18n.T("DM1, active trouble codes", "DM1, активные коды неисправностей"),
	65227: i18n.T("DM2, previous trouble codes", "DM2, прежние коды неисправностей"),
	65242: i18n.T("software identification", "идентификация ПО"),
	65248: i18n.T("vehicle distance", "пробег"),
	65253: i18n.T("engine hours", "моточасы"),
	65259: i18n.T("component identification", "идентификация узла"),
	65260: i18n.T("vehicle identification (VIN)", "идентификация автомобиля (VIN)"),
	65262: i18n.T("engine temperature", "температура двигателя"),
	65263: i18n.T("engine fluid level and pressure", "уровень и давление жидкостей двигателя"),
	65265: i18n.T("cruise control and vehicle speed", "круиз-контроль и скорость"),
	65266: i18n.T("fuel economy", "расход топлива"),
	65271: i18n.T("vehicle electrical power", "электропитание автомобиля"),
}

// DescribeRaw names the parameter group asked for.
func (h *Handler) DescribeRaw(req, resp []byte) i18n.Text {
	if len(req) < 3 {
		return nil
	}
	pgn := uint32(req[0])<<16 | uint32(req[1])<<8 | uint32(req[2])
	if name, ok := rawPGNs[pgn]; ok {
		return i18n.T(fmt.Sprintf("PGN %d (%s), %d bytes", pgn, name.Get("en"), len(resp)),
			fmt.Sprintf("PGN %d (%s), байтов: %d", pgn, name.Get("ru"), len(resp)))
	}
	return i18n.T(fmt.Sprintf("PGN %d, %d bytes", pgn, len(resp)), fmt.Sprintf("PGN %d, байтов: %d", pgn, len(resp)))
}

func (h *Handler) KeepAlive(ctx context.Context) error { return nil }

// Latest returns the newest broadcast messages for the bus monitor.
func (h *Handler) Latest() []Message {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Message
	for _, bySrc := range h.latest {
		for _, m := range bySrc {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PGN != out[j].PGN {
			return out[i].PGN < out[j].PGN
		}
		return out[i].Src < out[j].Src
	})
	return out
}

func (h *Handler) Close() error {
	h.cancel()
	<-h.done
	return h.link.Close()
}

func knownSPN(n uint32) bool {
	_, ok := SPNNameKnown(n)
	return ok
}
