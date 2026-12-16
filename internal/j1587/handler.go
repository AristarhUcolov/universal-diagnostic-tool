package j1587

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
)

// Link sends and receives J1708 messages. The adapter adds and checks
// the checksum and waits for a free bus.
type Link interface {
	Send(ctx context.Context, m Message) error
	Recv(ctx context.Context, timeout time.Duration) (Message, error)
	Name() string
	Close() error
}

// Errors of a Link.
var (
	ErrTimeout = errors.New("j1587: no message (timeout)")
	ErrClosed  = errors.New("j1587: link closed")
)

type sample struct {
	data []byte
	at   time.Time
}

type reply struct {
	mid  byte
	data []byte
}

type waiter struct {
	pid int
	mid int // -1: any unit
	ch  chan reply
}

// Handler presents a J1708 network as one control unit: values come from
// the parameters the units broadcast, trouble codes from the PID 194 of
// each unit.
type Handler struct {
	link     Link
	mu       sync.Mutex
	latest   map[int]map[byte]sample
	seen     map[byte]time.Time
	asked    map[int]time.Time
	sections Sections
	reqMu    sync.Mutex
	waits    []*waiter
	cancel   context.CancelFunc
	done     chan struct{}
	params   []ecu.Param
}

// NewHandler starts listening on the link.
func NewHandler(link Link) *Handler {
	ctx, cancel := context.WithCancel(context.Background())
	h := &Handler{link: link, latest: map[int]map[byte]sample{}, seen: map[byte]time.Time{}, asked: map[int]time.Time{},
		cancel: cancel, done: make(chan struct{})}
	note := i18n.T("Scaling from SAE J1587; not yet checked on a real truck.", "Масштаб по SAE J1587; на реальном грузовике ещё не проверялось.")
	for i := range LiveParams {
		l := &LiveParams[i]
		res := l.Scale
		if l.F {
			res *= 5.0 / 9
		}
		h.params = append(h.params, ecu.Param{ID: l.ParamID(), Name: PIDName(l.PID), Unit: l.Unit, Group: l.Group,
			Min: l.Min, Max: l.Max, Kind: "num", Digits: digits(res), Note: note})
	}
	go h.listen(ctx)
	return h
}

func digits(res float64) int {
	switch {
	case res >= 1:
		return 0
	case res >= 0.1:
		return 1
	default:
		return 2
	}
}

// How long to wait for the answers of all units, and of one unit. At
// 9600 baud a message takes 10 to 20 ms; units answer requests in their
// own time, between their broadcasts.
var (
	waitAll = 1500 * time.Millisecond
	waitOne = 800 * time.Millisecond
)

// Tool message identifiers: messages from other testers are not units.
func isTool(mid byte) bool { return mid == MIDTool || mid == 180 || mid == 182 }

func (h *Handler) listen(ctx context.Context) {
	defer close(h.done)
	for ctx.Err() == nil {
		m, err := h.link.Recv(ctx, 500*time.Millisecond)
		if err != nil {
			if errors.Is(err, ErrTimeout) {
				continue
			}
			if ctx.Err() != nil || errors.Is(err, ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		h.take(m)
	}
}

// take stores the parameters of a message and hands them to the
// requests waiting for them.
func (h *Handler) take(m Message) {
	if isTool(m.MID) {
		return
	}
	if m.Time.IsZero() {
		m.Time = time.Now()
	}
	params, _ := Split(m.Data)
	var got []Param
	h.mu.Lock()
	h.seen[m.MID] = m.Time
	for _, p := range params {
		if p.PID == PIDMultisection || p.PID == PIDMultisection2 {
			if whole, ok := h.sections.Add(m.MID, p.PID == PIDMultisection2, p.Data, m.Time); ok {
				got = append(got, whole)
			}
			continue
		}
		got = append(got, Param{PID: p.PID, Data: append([]byte(nil), p.Data...)})
	}
	for _, p := range got {
		if h.latest[p.PID] == nil {
			h.latest[p.PID] = map[byte]sample{}
		}
		h.latest[p.PID][m.MID] = sample{data: p.Data, at: m.Time}
	}
	h.mu.Unlock()
	if len(got) == 0 {
		return
	}
	h.reqMu.Lock()
	for _, w := range h.waits {
		for _, p := range got {
			if p.PID == w.pid && (w.mid < 0 || int(m.MID) == w.mid) {
				select {
				case w.ch <- reply{mid: m.MID, data: p.Data}:
				default:
				}
			}
		}
	}
	h.reqMu.Unlock()
}

func (h *Handler) watch(pid, mid int) *waiter {
	w := &waiter{pid: pid, mid: mid, ch: make(chan reply, 32)}
	h.reqMu.Lock()
	h.waits = append(h.waits, w)
	h.reqMu.Unlock()
	return w
}

func (h *Handler) unwatch(w *waiter) {
	h.reqMu.Lock()
	defer h.reqMu.Unlock()
	for i, x := range h.waits {
		if x == w {
			h.waits = append(h.waits[:i], h.waits[i+1:]...)
			return
		}
	}
}

func (h *Handler) send(ctx context.Context, data []byte) error {
	return h.link.Send(ctx, Message{MID: MIDTool, Priority: PriorityDiagnosis, Data: data})
}

// ask requests a parameter from one unit (mid >= 0) or from all of them
// and gathers the answers for wait; asking one unit returns with its
// answer.
func (h *Handler) ask(ctx context.Context, pid, mid int, wait time.Duration) ([]reply, error) {
	w := h.watch(pid, mid)
	defer h.unwatch(w)
	req := RequestAll(pid)
	if mid >= 0 {
		req = RequestFrom(pid, byte(mid))
	}
	if err := h.send(ctx, req); err != nil {
		return nil, err
	}
	var out []reply
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		select {
		case r := <-w.ch:
			out = append(out, r)
			if mid >= 0 {
				return out, nil
			}
		case <-t.C:
			return out, nil
		case <-ctx.Done():
			return out, ctx.Err()
		}
	}
}

// askAll requests several parameters from every unit, a little apart,
// and waits for all answers together.
func (h *Handler) askAll(ctx context.Context, wait time.Duration, pids ...int) (map[int][]reply, error) {
	out := make(map[int][]reply, len(pids))
	var mu sync.Mutex
	var wg sync.WaitGroup
	var firstErr error
	for i, pid := range pids {
		wg.Add(1)
		go func(i, pid int) {
			defer wg.Done()
			select {
			case <-time.After(time.Duration(i) * 60 * time.Millisecond):
			case <-ctx.Done():
				return
			}
			rs, err := h.ask(ctx, pid, -1, wait)
			mu.Lock()
			out[pid] = rs
			if err != nil && firstErr == nil {
				firstErr = err
			}
			mu.Unlock()
		}(i, pid)
	}
	wg.Wait()
	return out, firstErr
}

// units lists the units heard on the bus.
func (h *Handler) units() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]byte, 0, len(h.seen))
	for mid := range h.seen {
		out = append(out, mid)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// UnitName is how codes and the passport name a unit.
func UnitName(mid byte) string { return fmt.Sprintf("MID %d %s", mid, MIDName(mid).Get("en")) }

func (h *Handler) Describe() ecu.Description {
	var mids []string
	for _, m := range h.units() {
		mids = append(mids, fmt.Sprint(m))
	}
	addr := ""
	if len(mids) > 0 {
		addr = "MID " + strings.Join(mids, ", ")
	}
	return ecu.Description{ID: "j1587", Name: "SAE J1708/J1587 network", Protocol: h.link.Name(), Address: addr, Status: "unverified",
		Notes:        i18n.T("Built from SAE J1587; not yet tried on a real truck.", "Сделано по стандарту SAE J1587; на реальном грузовике ещё не проверялось."),
		Capabilities: []string{ecu.CapDTC, ecu.CapClear, ecu.CapLive, ecu.CapRaw}}
}

// ascii turns identification data into text; '*' separates fields.
func ascii(b []byte) string {
	s := strings.TrimRight(hexutil.ASCII(b), "* ")
	parts := strings.Split(s, "*")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, " / ")
}

func (h *Handler) Identify(ctx context.Context) ([]ecu.InfoItem, error) {
	var items []ecu.InfoItem
	add := func(key string, name i18n.Text, v string) {
		if v = strings.TrimSpace(v); v != "" {
			items = append(items, ecu.InfoItem{Key: key, Name: name, Value: v})
		}
	}
	unit := func(en, ru string, mid byte) i18n.Text {
		return i18n.T(en+" ("+MIDName(mid).Get("en")+")", ru+" ("+MIDName(mid).Get("ru")+")")
	}
	add("protocol", i18n.T("Protocol", "Протокол"), h.link.Name())
	var names []string
	for _, mid := range h.units() {
		names = append(names, UnitName(mid))
	}
	add("units", i18n.T("Units seen on the bus", "Блоки на шине"), strings.Join(names, ", "))
	got, err := h.askAll(ctx, waitAll, PIDVIN, PIDComponent, PIDSoftware, 245, 247)
	if err != nil && ctx.Err() != nil {
		return items, err
	}
	for _, r := range newest(got[PIDVIN]) {
		add(fmt.Sprintf("vin.%d", r.mid), unit("VIN", "VIN", r.mid), ascii(r.data))
	}
	for _, r := range newest(got[PIDComponent]) {
		// The first byte names the unit the identification is about.
		if len(r.data) > 1 {
			add(fmt.Sprintf("component.%d", r.mid), unit("Make / model / serial number", "Марка / модель / серийный номер", r.data[0]), ascii(r.data[1:]))
		}
	}
	for _, r := range newest(got[PIDSoftware]) {
		add(fmt.Sprintf("software.%d", r.mid), unit("Software", "ПО", r.mid), ascii(r.data))
	}
	for _, r := range newest(got[245]) {
		if v, ok := LiveByPID(245).Decode(r.data); ok {
			add(fmt.Sprintf("distance.%d", r.mid), unit("Total distance", "Общий пробег", r.mid), fmt.Sprintf("%.0f km", v))
		}
	}
	for _, r := range newest(got[247]) {
		if v, ok := LiveByPID(247).Decode(r.data); ok {
			add(fmt.Sprintf("hours.%d", r.mid), unit("Engine hours", "Моточасы", r.mid), fmt.Sprintf("%.1f h", v))
		}
	}
	return items, nil
}

// newest keeps the last answer of each unit, in the order they first
// answered.
func newest(rs []reply) []reply {
	at := map[byte]int{}
	var out []reply
	for _, r := range rs {
		if i, ok := at[r.mid]; ok {
			out[i] = r
			continue
		}
		at[r.mid] = len(out)
		out = append(out, r)
	}
	return out
}

// ReadDTC asks every unit for its codes (PID 194, active and inactive):
// first all at once, then each unit that kept silent on its own. A unit
// that answers neither but broadcast its active codes lately is taken
// from the broadcast. Units also broadcast their active codes about once
// a second, so every PID 194 of a unit in the window adds to its list.
func (h *Handler) ReadDTC(ctx context.Context) ([]dtc.DTC, error) {
	rs, err := h.ask(ctx, PIDDiag, -1, waitAll)
	if err != nil {
		return nil, err
	}
	got := map[byte][]Code{}
	answered := map[byte]bool{}
	add := func(mid byte, data []byte) {
		answered[mid] = true
		got[mid] = mergeCodes(got[mid], ParseCodes(data))
	}
	for _, r := range rs {
		add(r.mid, r.data)
	}
	units := h.units()
	for _, mid := range units {
		if answered[mid] || ctx.Err() != nil {
			continue
		}
		rs, _ := h.ask(ctx, PIDDiag, int(mid), waitOne)
		for _, r := range rs {
			add(r.mid, r.data)
		}
	}
	h.mu.Lock()
	for mid, s := range h.latest[PIDDiag] {
		if !answered[mid] && time.Since(s.at) < 30*time.Second {
			add(mid, s.data)
		}
	}
	h.mu.Unlock()
	if len(answered) == 0 && len(units) > 0 {
		return nil, errors.New("j1587: no unit answered the request for its trouble codes (PID 194)")
	}
	mids := make([]byte, 0, len(got))
	for mid := range got {
		mids = append(mids, mid)
	}
	sort.Slice(mids, func(i, j int) bool { return mids[i] < mids[j] })
	var out []dtc.DTC
	for _, mid := range mids {
		for _, c := range got[mid] {
			name, known := CodeName(mid, c)
			d := dtc.DTC{Code: c.String(), Raw: hexutil.Format(EncodeCodes([]Code{c})), Source: UnitName(mid), Protocol: "J1587",
				Desc: name, Detail: FMIName(c.FMI), Known: known, Active: c.Active, Confirmed: true,
				Extra: map[string]string{"mid": fmt.Sprint(mid), "fmi": fmt.Sprint(c.FMI)}}
			if c.SID {
				d.Extra["sid"] = fmt.Sprint(c.ID)
			} else {
				d.Extra["pid"] = fmt.Sprint(c.ID)
			}
			if c.Count >= 0 {
				d.Extra["oc"] = fmt.Sprint(c.Count)
			}
			if c.Active {
				d.Flags = []string{dtc.FlagActive}
			} else {
				d.Flags = []string{dtc.FlagHistory}
			}
			out = append(out, d)
		}
	}
	return out, nil
}

// mergeCodes adds codes to a unit's list: a code seen again takes the
// newer state, and its count when the newer message has one.
func mergeCodes(have, more []Code) []Code {
	for _, c := range more {
		found := false
		for i := range have {
			if have[i].SID == c.SID && have[i].ID == c.ID && have[i].FMI == c.FMI {
				have[i].Active = c.Active
				if c.Count >= 0 {
					have[i].Count = c.Count
				}
				found = true
				break
			}
		}
		if !found {
			have = append(have, c)
		}
	}
	return have
}

// ClearDTC asks each unit to clear the counts of all its codes (PID 195);
// a unit confirms with PID 196. Faults that are still present come back
// at once.
func (h *Handler) ClearDTC(ctx context.Context) error {
	units := h.units()
	if len(units) == 0 {
		return errors.New("j1587: no unit heard on the bus")
	}
	confirmed := 0
	for _, mid := range units {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		w := h.watch(PIDDiagResponse, int(mid))
		err := h.send(ctx, ClearAll(mid))
		if err == nil {
			select {
			case r := <-w.ch:
				// Bits 8-7 of the code character: 01 one count cleared,
				// 10 all counts cleared.
				if len(r.data) >= 2 && r.data[1]&0xC0 != 0 && r.data[1]&0xC0 != 0xC0 {
					confirmed++
				}
			case <-time.After(waitOne):
			case <-ctx.Done():
			}
		}
		h.unwatch(w)
		if err != nil {
			return err
		}
	}
	if confirmed == 0 {
		return errors.New("j1587: no unit confirmed clearing its codes (PID 196); read the codes again to see what is left")
	}
	return nil
}

func (h *Handler) Params() []ecu.Param { return h.params }

// maxAge is how long a broadcast value stays current: most parameters
// come every 0.1 to 1 s, some every 10 s, totals only on request.
func maxAge(pid int) time.Duration {
	switch {
	case onRequest[pid]:
		return 60 * time.Second
	case slow[pid]:
		return 25 * time.Second
	}
	return 5 * time.Second
}

// onRequest are parameters units send only when asked; slow ones are
// broadcast every 10 s.
var (
	onRequest = map[int]bool{158: true, 235: true, 236: true, 246: true, 247: true, 250: true}
	slow      = map[int]bool{86: true, 96: true, 98: true, 111: true, 171: true, 185: true, 244: true, 245: true}
)

func (h *Handler) Read(ctx context.Context, ids []string) ([]ecu.Value, error) {
	pids := make([]int, len(ids))
	var ask []int
	waitFor := false
	h.mu.Lock()
	for i, id := range ids {
		pids[i] = -1
		var pid int
		if _, err := fmt.Sscanf(id, "j1587.pid%d", &pid); err != nil || LiveByPID(pid) == nil {
			continue
		}
		pids[i] = pid
		if !onRequest[pid] && !slow[pid] {
			continue
		}
		newest := time.Time{}
		for _, s := range h.latest[pid] {
			if s.at.After(newest) {
				newest = s.at
			}
		}
		if time.Since(newest) > 5*time.Second && time.Since(h.asked[pid]) > 5*time.Second {
			ask = append(ask, pid)
			h.asked[pid] = time.Now()
			waitFor = waitFor || newest.IsZero()
		}
	}
	h.mu.Unlock()
	if len(ask) > 0 {
		wait := 50 * time.Millisecond
		if waitFor {
			wait = waitOne
		}
		if _, err := h.askAll(ctx, wait, ask...); err != nil && ctx.Err() != nil {
			return nil, err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ecu.Value, 0, len(ids))
	for i, id := range ids {
		v := ecu.Value{ID: id}
		if pids[i] >= 0 {
			v.V, v.Raw, v.OK = h.best(LiveByPID(pids[i]))
		}
		out = append(out, v)
	}
	return out, nil
}

// best returns a parameter's current value: the engine's (MID 128) when
// it sends one, otherwise the newest. h.mu is held.
func (h *Handler) best(l *Live) (float64, string, bool) {
	var (
		val    float64
		raw    string
		found  bool
		engine bool
		at     time.Time
	)
	for mid, s := range h.latest[l.PID] {
		if time.Since(s.at) >= maxAge(l.PID) {
			continue
		}
		v, ok := l.Decode(s.data)
		if !ok {
			continue
		}
		isEngine := mid == MIDEngine
		if !found || (isEngine && !engine) || (isEngine == engine && s.at.After(at)) {
			val, raw, found, engine, at = v, hexutil.Format(s.data), true, isEngine, s.at
		}
	}
	return val, raw, found
}

func (h *Handler) Actuators() []ecu.Actuator { return nil }

func (h *Handler) Actuate(ctx context.Context, id, action string, value float64) (string, error) {
	return "", errors.New("J1587 output tests are not supported")
}

// notRequestable are parameters the terminal does not ask for: requests,
// transport, proprietary data, and the anti-theft and immobiliser ones.
var notRequestable = map[int]bool{0: true, 128: true, 192: true, 195: true, 196: true, 197: true, 198: true,
	221: true, 222: true, 224: true, 254: true, 255: true}

// Raw requests a parameter: one byte, the PID (page 1), optionally
// followed by the MID of one unit. The answer is the MID of the unit
// that answered first and the parameter's data.
func (h *Handler) Raw(ctx context.Context, req []byte) ([]byte, error) {
	if len(req) < 1 || len(req) > 2 {
		return nil, errors.New("enter a parameter number (PID) as one byte, optionally followed by a unit MID: C2 80 asks the engine (MID 128) for its trouble codes (PID 194)")
	}
	pid := int(req[0])
	if notRequestable[pid] {
		return nil, fmt.Errorf("PID %d cannot be requested from the terminal", pid)
	}
	mid := -1
	if len(req) == 2 {
		mid = int(req[1])
	}
	rs, err := h.ask(ctx, pid, mid, waitAll)
	if err != nil {
		return nil, err
	}
	if len(rs) == 0 {
		return nil, fmt.Errorf("no unit answered for PID %d", pid)
	}
	return append([]byte{rs[0].mid}, rs[0].data...), nil
}

// DescribeRaw names the unit that answered and the parameter asked for.
func (h *Handler) DescribeRaw(req, resp []byte) i18n.Text {
	if len(req) == 0 || len(resp) == 0 {
		return nil
	}
	mid, pid := MIDName(resp[0]), PIDName(int(req[0]))
	return i18n.T(fmt.Sprintf("MID %d (%s), PID %d (%s)", resp[0], mid.Get("en"), req[0], pid.Get("en")),
		fmt.Sprintf("MID %d (%s), PID %d (%s)", resp[0], mid.Get("ru"), req[0], pid.Get("ru")))
}

func (h *Handler) KeepAlive(ctx context.Context) error { return nil }

func (h *Handler) Close() error {
	h.cancel()
	<-h.done
	return h.link.Close()
}
