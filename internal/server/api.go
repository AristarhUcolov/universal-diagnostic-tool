package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ble"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/bridge"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/desktop"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j2534"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/pcan"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/repair"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/rp1210"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/serial"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/settings"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/sim"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/socketcan"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/update"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vehicle"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/version"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vin"
)

var errNotConnected = errors.New("not connected to a vehicle")

func (s *Server) apiInfo(w http.ResponseWriter, r *http.Request) {
	db := dtc.Default()
	fams := map[string]int{}
	for _, f := range db.Families() {
		fams[f] = db.Count(f)
	}
	writeJSON(w, map[string]any{
		"name": version.Name, "version": version.Version, "os": runtime.GOOS, "arch": runtime.GOARCH,
		"configDir": settings.Dir(), "data": settings.Current(), "logFile": s.journal.FilePath(), "systemLanguage": desktop.SystemLanguage(),
		"definitions": len(ecu.Builtin().All()), "definitionErrors": ecu.Builtin().Errors(),
		"dtcFamilies": fams, "lanUrl": s.LANURL(), "firstRun": s.firstRun,
	})
}

func (s *Server) apiPorts(w http.ResponseWriter, r *http.Request) {
	ports, err := serial.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if ports == nil {
		ports = []serial.PortInfo{}
	}
	writeJSON(w, ports)
}

func (s *Server) apiAdapters(w http.ResponseWriter, r *http.Request) {
	jd, _ := j2534.ListDevices()
	rp, _ := rp1210.ListAdapters()
	writeJSON(w, map[string]any{
		"adapters": vehicle.Adapters(), "profiles": vehicle.Profiles, "simVariants": sim.Variants,
		"j2534": jd, "rp1210": rp, "socketcan": socketcan.Interfaces(), "pcan": pcan.Channels,
	})
}

func (s *Server) apiDefinitions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"definitions": ecu.Builtin().Summaries(), "errors": ecu.Builtin().Errors(),
		"folder": settings.Sub("definitions")})
}

func (s *Server) apiGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.prefs())
}

// apiSetSettings applies the fields the interface sends and keeps the
// others. The last connection and the chosen live values are the
// server's own: a window that loaded the settings earlier must not turn
// them back.
func (s *Server) apiSetSettings(w http.ResponseWriter, r *http.Request) {
	var patch map[string]json.RawMessage
	if err := readJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	delete(patch, "last")
	delete(patch, "liveParams")
	body, _ := json.Marshal(patch)
	var bad error
	out, err := s.changePrefs(func(st *settings.Settings) {
		next := st.Clone()
		if _, ok := patch["gauges"]; ok {
			next.Gauges = nil // replaced, not merged
		}
		if bad = json.Unmarshal(body, &next); bad != nil {
			return
		}
		if next.Gauges == nil {
			next.Gauges = map[string][]string{}
		}
		*st = next
	})
	if bad != nil {
		writeError(w, http.StatusBadRequest, bad)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) apiConnect(w http.ResponseWriter, r *http.Request) {
	var cfg vehicle.Config
	if err := readJSON(r, &cfg); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if cfg.Adapter == "" {
		writeError(w, http.StatusBadRequest, errors.New("choose an adapter"))
		return
	}
	// "Try the simulator" keeps the user's own last connection.
	if r.URL.Query().Get("try") != "1" {
		_, _ = s.changePrefs(func(st *settings.Settings) { st.Last = cfg })
	}
	s.mgr.connect(cfg, func(sess *vehicle.Session) { go s.pumpSession(sess) })
	writeJSON(w, map[string]string{"state": StateConnecting})
}

func (s *Server) apiDisconnect(w http.ResponseWriter, r *http.Request) {
	s.mgr.disconnect()
	writeJSON(w, map[string]string{"state": StateIdle})
}

type ecuView struct {
	ID        string          `json:"id"`
	Desc      ecu.Description `json:"desc"`
	Params    int             `json:"params"`
	Actuators int             `json:"actuators"`
}

func (s *Server) statusView() map[string]any {
	state, errText, errCode, progress := s.mgr.status()
	out := map[string]any{"state": state, "error": errText, "errorCode": errCode, "progress": progress, "version": version.Version}
	if sess := s.mgr.session(); sess != nil {
		var ecus []ecuView
		for _, e := range sess.ECUs() {
			h := e.Handler()
			ecus = append(ecus, ecuView{ID: e.ID, Desc: h.Describe(), Params: len(h.Params()), Actuators: len(h.Actuators())})
		}
		out["ecus"] = ecus
		out["adapter"] = sess.Adapter
		out["config"] = sess.Config
		out["started"] = sess.Started
		out["canBus"] = sess.Bus() != nil
		out["busListenOnly"] = sess.BusListenOnly()
		out["simulator"] = sess.World() != nil
		if live, on := sess.LiveRunning(); on {
			out["live"] = live
		}
		if f := sess.Recording(); f != "" {
			out["recording"] = f
		}
	}
	s.bridgeMu.Lock()
	if s.bridge != nil {
		out["bridge"] = map[string]any{"addr": s.bridge.Addr(), "clients": s.bridge.Clients()}
	}
	s.bridgeMu.Unlock()
	s.scanMu.Lock()
	if s.scanTotal > 0 {
		out["scan"] = map[string]int{"done": s.scanDone, "total": s.scanTotal}
	}
	s.scanMu.Unlock()
	return out
}

// apiScan runs the system scan: it looks for the control units the
// connection did not find and adds them. The progress goes out with the
// status.
func (s *Server) apiScan(w http.ResponseWriter, r *http.Request) {
	sess := s.mgr.session()
	if sess == nil {
		writeError(w, http.StatusConflict, errNotConnected)
		return
	}
	ctx, cancel := ctxFor(r, 2*time.Minute)
	defer cancel()
	setProgress := func(done, total int) {
		s.scanMu.Lock()
		s.scanDone, s.scanTotal = done, total
		s.scanMu.Unlock()
		s.notifyStatus()
	}
	units, err := sess.Scan(ctx, setProgress)
	if !errors.Is(err, vehicle.ErrScanBusy) {
		setProgress(0, 0)
	}
	if err != nil && len(units) == 0 {
		writeError(w, http.StatusConflict, err)
		return
	}
	if units == nil {
		units = []vehicle.ScanUnit{}
	}
	writeJSON(w, map[string]any{"units": units})
}

func (s *Server) apiStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.statusView())
}

func (s *Server) apiVoltage(w http.ResponseWriter, r *http.Request) {
	sess := s.mgr.session()
	if sess == nil {
		writeError(w, http.StatusConflict, errNotConnected)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	v, err := sess.Voltage(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, map[string]float64{"voltage": v})
}

// handler resolves the control unit of a request.
func (s *Server) handler(w http.ResponseWriter, r *http.Request) (ecu.Handler, *vehicle.Session, bool) {
	sess := s.mgr.session()
	if sess == nil {
		writeError(w, http.StatusConflict, errNotConnected)
		return nil, nil, false
	}
	e, err := sess.ECU(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return nil, nil, false
	}
	sess.Touch()
	return e.Handler(), sess, true
}

func ctxFor(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

func (s *Server) apiIdentify(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	ctx, cancel := ctxFor(r, 30*time.Second)
	defer cancel()
	items, err := h.Identify(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, map[string]any{"desc": h.Describe(), "items": items})
}

func (s *Server) apiDTC(w http.ResponseWriter, r *http.Request) {
	h, sess, ok := s.handler(w, r)
	if !ok {
		return
	}
	ctx, cancel := ctxFor(r, 30*time.Second)
	defer cancel()
	codes, err := h.ReadDTC(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if codes == nil {
		codes = []dtc.DTC{}
	}
	names := make([]string, len(codes))
	for i := range codes {
		codes[i].Hint = repair.Match(codes[i].Code, codes[i].Desc)
		names[i] = codes[i].Code
	}
	journal.Infof(s.journal, "app", "read %d trouble code(s)%s", len(codes), codeSummary(codes))
	if e, err := sess.ECU(r.PathValue("id")); err == nil {
		s.garageRecord(sess, e, codes, false)
	}
	writeJSON(w, map[string]any{"codes": codes, "flagNames": dtc.FlagNames, "time": time.Now(),
		"findings": nonNil(repair.Correlate(names))})
}

// codeSummary lists the codes for the journal, so that a log someone
// shares tells what was read and not only how many:
// ": P0301 (confirmed, MIL, 7E8), SPN 110 FMI 0 (active, seen 3 times)".
func codeSummary(codes []dtc.DTC) string {
	if len(codes) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(": ")
	for i, d := range codes {
		if i == 40 {
			fmt.Fprintf(&b, ", and %d more", len(codes)-i)
			break
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(d.Code)
		var st []string
		for _, f := range []struct {
			on   bool
			name string
		}{{d.Active, "active"}, {d.Confirmed, "confirmed"}, {d.Pending, "pending"}, {d.Permanent, "permanent"}, {d.MIL, "MIL"}} {
			if f.on {
				st = append(st, f.name)
			}
		}
		if oc := d.Extra["oc"]; oc != "" && oc != "0" {
			st = append(st, "seen "+oc+" times")
		}
		if d.Source != "" {
			st = append(st, d.Source)
		}
		if len(st) > 0 {
			b.WriteString(" (" + strings.Join(st, ", ") + ")")
		}
	}
	return b.String()
}

// apiAnalyze tells what codes point to together: the codes of all the
// control units of a car (the system scan) or typed in by hand.
func (s *Server) apiAnalyze(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("codes")
	if len(q) > 4000 {
		writeError(w, http.StatusBadRequest, errors.New("too many codes"))
		return
	}
	codes := strings.FieldsFunc(q, func(c rune) bool { return c == ',' || c == ' ' || c == ';' })
	writeJSON(w, map[string]any{"findings": nonNil(repair.Correlate(codes))})
}

// nonNil makes an empty list encode as [] rather than null.
func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

func (s *Server) apiClearDTC(w http.ResponseWriter, r *http.Request) {
	h, sess, ok := s.handler(w, r)
	if !ok {
		return
	}
	ctx, cancel := ctxFor(r, 30*time.Second)
	defer cancel()
	if err := h.ClearDTC(ctx); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	journal.Infof(s.journal, "app", "trouble codes cleared")
	if e, err := sess.ECU(r.PathValue("id")); err == nil {
		s.garageRecord(sess, e, nil, true)
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) apiFreeze(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	ff, isFF := h.(ecu.FreezeFrameReader)
	if !isFF {
		writeJSON(w, map[string]any{"supported": false})
		return
	}
	ctx, cancel := ctxFor(r, 30*time.Second)
	defer cancel()
	vals, err := ff.FreezeFrame(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, map[string]any{"supported": true, "values": vals, "params": ecu.ParamIndex(h.Params())})
}

// apiDTCDetail reads what a control unit stored with one code (UDS
// snapshots and extended data); code is the code as the unit sent it.
func (s *Server) apiDTCDetail(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	dr, isDR := h.(ecu.DTCDetailReader)
	if !isDR || !slices.Contains(h.Describe().Capabilities, ecu.CapDTCDetail) {
		writeJSON(w, map[string]any{"supported": false})
		return
	}
	code := strings.ReplaceAll(r.URL.Query().Get("code"), " ", "")
	if b, err := hexutil.Parse(code); err != nil || len(b) != 3 {
		writeError(w, http.StatusBadRequest, errors.New("the code is three bytes as the unit sent it, such as 403101"))
		return
	}
	ctx, cancel := ctxFor(r, 30*time.Second)
	defer cancel()
	d, err := dr.DTCDetail(ctx, code)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, map[string]any{"supported": true, "detail": d})
}

func (s *Server) apiReadiness(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	rr, isRR := h.(ecu.ReadinessReader)
	if !isRR {
		writeJSON(w, map[string]any{"supported": false})
		return
	}
	ctx, cancel := ctxFor(r, 20*time.Second)
	defer cancel()
	mil, n, mons, err := rr.Readiness(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, map[string]any{"supported": true, "mil": mil, "count": n, "monitors": mons})
}

// apiBLEScan lists the Bluetooth LE devices advertising nearby, OBD
// adapters first.
func (s *Server) apiBLEScan(w http.ResponseWriter, r *http.Request) {
	sec, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
	if sec <= 0 || sec > 20 {
		sec = 6
	}
	ctx, cancel := ctxFor(r, time.Duration(sec+5)*time.Second)
	defer cancel()
	devs, err := ble.Scan(ctx, time.Duration(sec)*time.Second)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	if devs == nil {
		devs = []ble.Device{}
	}
	writeJSON(w, map[string]any{"devices": devs})
}

// apiTests returns the on-board monitoring test results (OBD-II
// service $06).
func (s *Server) apiTests(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	tr, isTR := h.(ecu.TestReader)
	if !isTR {
		writeJSON(w, map[string]any{"supported": false})
		return
	}
	ctx, cancel := ctxFor(r, 90*time.Second)
	defer cancel()
	res, err := tr.TestResults(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, map[string]any{"supported": true, "results": res})
}

func (s *Server) apiParams(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	ps := h.Params()
	if ps == nil {
		ps = []ecu.Param{}
	}
	desc := h.Describe()
	key := desc.Definition
	if key == "" {
		key = desc.ID
	}
	writeJSON(w, map[string]any{"params": ps, "selected": s.prefs().LiveParams[key], "key": key})
}

func (s *Server) apiRead(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := ctxFor(r, 20*time.Second)
	defer cancel()
	vals, err := h.Read(ctx, in.IDs)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, map[string]any{"values": vals})
}

func (s *Server) apiActuators(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	acts := h.Actuators()
	if acts == nil {
		acts = []ecu.Actuator{}
	}
	writeJSON(w, map[string]any{"actuators": acts})
}

func (s *Server) apiActuate(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	var in struct {
		ID     string  `json:"id"`
		Action string  `json:"action"`
		Value  float64 `json:"value"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := ctxFor(r, 15*time.Second)
	defer cancel()
	journal.Infof(s.journal, "app", "output test %s: %s %v", in.ID, in.Action, in.Value)
	resp, err := h.Actuate(ctx, in.ID, in.Action, in.Value)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "response": resp})
}

// apiRepair returns the repair advice the interface shows next to
// trouble codes.
func (s *Server) apiRepair(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"hints": repair.All()})
}

// apiReset restarts the control unit and restores communication.
func (s *Server) apiReset(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	rs, can := h.(ecu.Resetter)
	if !can {
		writeError(w, http.StatusBadRequest, errors.New("this control unit cannot be restarted from the program"))
		return
	}
	ctx, cancel := ctxFor(r, 25*time.Second)
	defer cancel()
	journal.Infof(s.journal, "app", "restarting the control unit")
	if err := rs.Reset(ctx); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	journal.Infof(s.journal, "app", "control unit restarted, communication restored")
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) apiRaw(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	var in struct {
		Hex string `json:"hex"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	req, err := hexutil.Parse(in.Hex)
	if err != nil || len(req) == 0 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("enter bytes in hex, e.g. 21 01: %v", err))
		return
	}
	ctx, cancel := ctxFor(r, 20*time.Second)
	defer cancel()
	out := map[string]any{"request": hexutil.Format(req)}
	// The answer is named by its service (KWP2000, UDS, OBD), or by the
	// handler when its protocol has none.
	describe := func(b []byte) any { return describeAnswer(b) }
	if d, own := h.(ecu.RawDescriber); own {
		describe = func(b []byte) any { return d.DescribeRaw(req, b) }
	} else {
		out["service"] = diag.ServiceName(req[0])
	}
	type rawAll interface {
		RawAll(context.Context, []byte) ([]diag.Message, error)
	}
	if ra, isAll := h.(rawAll); isAll {
		msgs, err := ra.RawAll(ctx, req)
		var answers []map[string]any
		for _, m := range msgs {
			answers = append(answers, map[string]any{"from": fmt.Sprintf("%X", m.Src), "hex": hexutil.Format(m.Data), "text": describe(m.Data)})
		}
		out["answers"] = answers
		if err != nil {
			out["error"] = err.Error()
		}
		writeJSON(w, out)
		return
	}
	resp, err := h.Raw(ctx, req)
	if len(resp) > 0 {
		out["answers"] = []map[string]any{{"hex": hexutil.Format(resp), "text": describe(resp), "ascii": hexutil.Printable(resp)}}
	}
	if err != nil {
		out["error"] = err.Error()
	}
	writeJSON(w, out)
}

func describeAnswer(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if b[0] == 0x7F && len(b) >= 3 {
		return fmt.Sprintf("negative: %s (%s)", diag.NRCName(b[2]), diag.ServiceName(b[1]))
	}
	return diag.ServiceName(b[0])
}

func (s *Server) apiBlocks(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	br, isBR := h.(ecu.BlockReader)
	if !isBR {
		writeJSON(w, map[string]any{"supported": false})
		return
	}
	writeJSON(w, map[string]any{"supported": true, "blocks": br.Blocks()})
}

func (s *Server) apiBlock(w http.ResponseWriter, r *http.Request) {
	h, _, ok := s.handler(w, r)
	if !ok {
		return
	}
	br, isBR := h.(ecu.BlockReader)
	if !isBR {
		writeError(w, http.StatusBadRequest, errors.New("this control unit has no raw records"))
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := ctxFor(r, 10*time.Second)
	defer cancel()
	data, err := br.ReadBlock(ctx, in.ID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	bytes := make([]int, len(data))
	for i, b := range data {
		bytes[i] = int(b)
	}
	writeJSON(w, map[string]any{"id": in.ID, "bytes": bytes, "hex": hexutil.Format(data), "time": time.Now()})
}

func (s *Server) apiLiveStart(w http.ResponseWriter, r *http.Request) {
	sess := s.mgr.session()
	if sess == nil {
		writeError(w, http.StatusConflict, errNotConnected)
		return
	}
	var cfg vehicle.LiveConfig
	if err := readJSON(r, &cfg); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if e, err := sess.ECU(cfg.ECU); err == nil {
		d := e.Handler().Describe()
		key := d.Definition
		if key == "" {
			key = d.ID
		}
		params := append([]string(nil), cfg.Params...)
		_, _ = s.changePrefs(func(st *settings.Settings) { st.LiveParams[key] = params })
	}
	if err := sess.StartLive(cfg); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.notifyStatus()
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) apiLiveStop(w http.ResponseWriter, r *http.Request) {
	if sess := s.mgr.session(); sess != nil {
		sess.StopLive()
	}
	s.notifyStatus()
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) apiRecordStart(w http.ResponseWriter, r *http.Request) {
	sess := s.mgr.session()
	if sess == nil {
		writeError(w, http.StatusConflict, errNotConnected)
		return
	}
	path := filepath.Join(settings.Sub("recordings"), "live-"+time.Now().Format("20060102-150405")+".csv")
	if err := sess.StartRecording(path); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.notifyStatus()
	writeJSON(w, map[string]string{"file": path})
}

func (s *Server) apiRecordStop(w http.ResponseWriter, r *http.Request) {
	path := ""
	if sess := s.mgr.session(); sess != nil {
		path = sess.StopRecording()
	}
	s.notifyStatus()
	writeJSON(w, map[string]string{"file": path})
}

func (s *Server) apiMonitorStart(w http.ResponseWriter, r *http.Request) {
	sess := s.mgr.session()
	if sess == nil {
		writeError(w, http.StatusConflict, errNotConnected)
		return
	}
	if err := sess.StartMonitor(); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) apiMonitorStop(w http.ResponseWriter, r *http.Request) {
	if sess := s.mgr.session(); sess != nil {
		sess.StopMonitor()
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) apiMonitorSend(w http.ResponseWriter, r *http.Request) {
	sess := s.mgr.session()
	if sess == nil {
		writeError(w, http.StatusConflict, errNotConnected)
		return
	}
	var in struct {
		Frame string `json:"frame"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := sess.SendFrame(r.Context(), in.Frame); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	journal.Infof(s.journal, "can", "frame sent by the user: %s", in.Frame)
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) apiDTCSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	writeJSON(w, map[string]any{"results": dtc.Default().Search(q, 200)})
}

func (s *Server) apiJournal(w http.ResponseWriter, r *http.Request) {
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 2000
	}
	entries := s.journal.Since(since, limit)
	if entries == nil {
		entries = []journal.Entry{}
	}
	writeJSON(w, map[string]any{"entries": entries, "last": s.journal.Last(), "file": s.journal.FilePath()})
}

func (s *Server) apiJournalCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=udt-journal-"+time.Now().Format("20060102-150405")+".csv")
	_ = s.journal.WriteCSV(w)
}

func (s *Server) apiJournalClear(w http.ResponseWriter, r *http.Request) {
	s.journal.Clear()
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) apiBridgeStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Addr string `json:"addr"`
	}
	_ = readJSON(r, &in)
	if in.Addr == "" {
		in.Addr = s.prefs().BridgeAddr
	}
	s.stopBridge()
	b, err := bridge.Start(in.Addr, s.mgr.session, s.journal, s.prefs().BridgeWrites)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.bridgeMu.Lock()
	s.bridge = b
	s.bridgeMu.Unlock()
	s.notifyStatus()
	writeJSON(w, map[string]any{"addr": b.Addr(), "lanIp": localIP()})
}

func (s *Server) apiBridgeStop(w http.ResponseWriter, r *http.Request) {
	s.stopBridge()
	s.notifyStatus()
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) stopBridge() {
	s.bridgeMu.Lock()
	defer s.bridgeMu.Unlock()
	if s.bridge != nil {
		s.bridge.Close()
		s.bridge = nil
	}
}

func (s *Server) apiSimControl(w http.ResponseWriter, r *http.Request) {
	sess := s.mgr.session()
	if sess == nil || sess.World() == nil {
		writeError(w, http.StatusConflict, errors.New("the simulator is not running"))
		return
	}
	var in struct {
		Action string `json:"action"`
		Code   string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	e := sess.World().Engine
	switch in.Action {
	case "rev":
		e.Rev(3*time.Second, 0.35)
	case "start":
		e.SetRunning(true)
	case "stop":
		e.SetRunning(false)
	case "drive":
		e.SetDriving(true)
	case "park":
		e.SetDriving(false)
	case "launch":
		e.Launch()
	case "overheat":
		e.SetOverheat(true)
	case "cool":
		e.SetOverheat(false)
	case "fault":
		code := in.Code
		if code == "" {
			code = "P0300"
		}
		e.AddFault(sim.Fault{Code: code, Mikas: 53, VAG: 16684, Active: true})
	default:
		writeError(w, http.StatusBadRequest, fmt.Errorf("unknown action %q", in.Action))
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) apiOpenFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind string `json:"kind"`
	}
	_ = readJSON(r, &in)
	if !isLoopback(r) {
		writeError(w, http.StatusForbidden, errors.New("only on this computer"))
		return
	}
	p := openFolderPath(in.Kind)
	if _, err := os.Stat(p); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	_ = desktop.OpenBrowser(p)
	writeJSON(w, map[string]string{"path": p})
}

// externalLinks are the pages the interface may open in the system
// browser. The program's own window (WebView2) does not open links by
// itself, and anything else passed to the shell could start a program.
var externalLinks = []string{
	"https://ko-fi.com/AristarhUcolov",
	"https://buymeacoffee.com/aristarh.ucolov",
	"https://www.donationalerts.com/c/aristarh_ucolov",
	"https://github.com/AristarhUcolov/universal-diagnostic-tool",
}

// openExternal opens a page in the system browser (replaced in tests).
var openExternal = desktop.OpenBrowser

func allowedLink(u string) bool {
	for _, c := range u {
		if c <= ' ' || strings.ContainsRune("\"'<>\\^`{|}", c) {
			return false
		}
	}
	for _, l := range externalLinks {
		if u == l || strings.HasPrefix(u, l+"/") {
			return true
		}
	}
	return false
}

func (s *Server) apiOpenURL(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL string `json:"url"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if !isLoopback(r) || !allowedLink(in.URL) {
		writeError(w, http.StatusForbidden, errors.New("this link cannot be opened from here"))
		return
	}
	if err := openExternal(in.URL); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// apiUpdate tells whether a newer release is out. With the check switched
// off in the settings it asks GitHub only when the user presses the
// button (force=1).
func (s *Server) apiUpdate(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	if !force && !s.prefs().Updates {
		writeJSON(w, update.Result{Current: version.Version})
		return
	}
	writeJSON(w, s.updates.Check(r.Context(), force))
}

// apiEvents streams status changes, live values, bus monitor snapshots
// and journal entries as server-sent events.
func (s *Server) apiEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	send := func(typ string, v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ, b); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	statusCh := make(chan struct{}, 1)
	s.statusMu.Lock()
	s.statusSubs[statusCh] = true
	s.statusMu.Unlock()
	defer func() {
		s.statusMu.Lock()
		delete(s.statusSubs, statusCh)
		s.statusMu.Unlock()
	}()
	jid, jch := s.journal.Subscribe(1024)
	defer s.journal.Unsubscribe(jid)

	var sess *vehicle.Session
	var sid int
	var sch <-chan vehicle.Event
	attach := func() {
		cur := s.mgr.session()
		if cur == sess {
			return
		}
		if sess != nil {
			sess.Unsubscribe(sid)
		}
		sess, sch = cur, nil
		if sess != nil {
			sid, sch = sess.Subscribe()
		}
	}
	defer func() {
		if sess != nil {
			sess.Unsubscribe(sid)
		}
	}()
	attach()
	if !send("status", s.statusView()) {
		return
	}
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	flushJournal := time.NewTicker(300 * time.Millisecond)
	defer flushJournal.Stop()
	var pending []journal.Entry
	for {
		select {
		case <-r.Context().Done():
			return
		case <-statusCh:
			attach()
			if !send("status", s.statusView()) {
				return
			}
		case ev, ok := <-sch:
			if !ok {
				sch = nil
				continue
			}
			if !send(ev.Type, ev) {
				return
			}
		case e, ok := <-jch:
			if ok {
				pending = append(pending, e)
			}
		case <-flushJournal.C:
			if len(pending) > 0 {
				if !send("journal", pending) {
					return
				}
				pending = nil
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

// pumpSession forwards session status changes (live data stopping) to
// the event streams.
func (s *Server) pumpSession(sess *vehicle.Session) {
	id, ch := sess.Subscribe()
	defer sess.Unsubscribe(id)
	for ev := range ch {
		if ev.Type == "status" {
			s.notifyStatus()
		}
	}
}

// apiVIN decodes a vehicle identification number offline.
func (s *Server) apiVIN(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query().Get("v")
	if strings.TrimSpace(v) == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("enter a VIN"))
		return
	}
	if len(v) > 64 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("a VIN has 17 characters"))
		return
	}
	writeJSON(w, vin.Decode(v))
}
