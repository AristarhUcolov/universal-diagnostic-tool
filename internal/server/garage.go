package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/garage"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vehicle"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vin"
)

// garageState remembers which vehicle the current connection is, so the
// control unit is asked only once. identMu lets one identification run at
// a time; mu only guards the answer, so the garage list never waits for a
// slow control unit.
type garageState struct {
	identMu sync.Mutex
	mu      sync.Mutex
	sess    *vehicle.Session
	who     garage.Identity

	// Readings and clearings go to one worker in the order they happened,
	// so a reading, a clearing and the next reading are kept in that
	// order whatever time the first identification takes.
	qmu    sync.Mutex
	queue  chan garageEvent
	closed bool
	stop   context.CancelFunc
	done   chan struct{}
	// sim keeps simulator sessions too (tests); the program leaves them
	// out of the user's history.
	sim atomic.Bool
}

// garageEvent is one reading or clearing to keep, with the time it
// happened.
type garageEvent struct {
	sess    *vehicle.Session
	unit    garage.Unit
	codes   []garage.Code
	cleared bool
	at      time.Time
}

// known returns the vehicle found for the connection, if any.
func (g *garageState) known(sess *vehicle.Session) (garage.Identity, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sess == sess && g.who.ID() != "" {
		return g.who, true
	}
	return garage.Identity{}, false
}

// vinFromItems finds a valid VIN among identification items.
func vinFromItems(items []ecu.InfoItem) string {
	for _, it := range items {
		key := strings.ToLower(it.Key)
		if key != "vin" && !strings.HasPrefix(key, "vin.") && key != "did.f190" {
			continue
		}
		v := vin.Normalize(it.Value)
		if vinPattern.MatchString(v) && plausibleVIN(v) && vin.Decode(v).Valid {
			return v
		}
	}
	return ""
}

// plausibleVIN leaves out the placeholders of units whose VIN was never
// written (all zeros, all F): a real VIN has many different characters.
func plausibleVIN(v string) bool {
	seen := map[rune]bool{}
	for _, c := range v {
		seen[c] = true
	}
	return len(seen) >= 5
}

// unstableKeys are identification items that may differ on the next
// visit of the same vehicle: counters and distances, the units that
// happened to answer in time, the current diagnostic session, and what
// depends on the adapter (the protocol line, the K-Line key bytes that not
// every adapter tells). They are prefixes, so "ign." covers every unit.
var unstableKeys = []string{
	"ign.", "obdcond.", "iumpr.", // drive and monitor counters
	"milkm.", "clearkm.", "milmin.", "clearmin.", // J1939 DM21 distance and time
	"distance.", "hours.", // J1587 odometer and engine hours
	"units", "controllers", // a slow unit may miss one reading
	"did.f186",             // active diagnostic session
	"protocol", "keybytes", // depend on the adapter
}

// weakKeys are the same on every vehicle with that control unit: a
// vehicle is not known by them alone.
var weakKeys = []string{"definition", "version", "standard", "fuel", "obd.", "livetable"}

func hasPrefix(k string, list []string) bool {
	for _, p := range list {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

// unitRef tells a control unit on every visit: its name and address. The
// OBD-II view lists the units that answered as its address, which may
// change, so it is known by its name.
func unitRef(d ecu.Description) string {
	if d.ID == "obd" || d.Address == "" || strings.Contains(d.Address, ",") {
		return d.Name
	}
	return d.Name + "@" + d.Address
}

// unitKey is what a control unit tells about itself that does not change:
// its name and address, software and calibration numbers. Counters,
// distances, errors and what depends on the adapter are left out. strong
// is false when only items that every car with the unit shares are left.
func unitKey(d ecu.Description, items []ecu.InfoItem) (key string, strong bool) {
	var parts []string
	for _, it := range items {
		k := strings.ToLower(it.Key)
		v := strings.TrimSpace(it.Value)
		if v == "" || strings.HasSuffix(k, "error") || hasPrefix(k, unstableKeys) {
			continue
		}
		parts = append(parts, k+"="+v)
		if !hasPrefix(k, weakKeys) {
			strong = true
		}
	}
	sort.Strings(parts)
	return unitRef(d) + "|" + strings.Join(parts, "|"), strong
}

// incomplete tells that an identification was cut short: an item reports
// an error, so the key would lack what the unit tells on other visits.
func incomplete(items []ecu.InfoItem) bool {
	for _, it := range items {
		if strings.HasSuffix(strings.ToLower(it.Key), "error") {
			return true
		}
	}
	return false
}

// vehicleIdentity finds out which vehicle the connection is: by the VIN
// its first control unit tells, or else by what that unit tells about
// itself. A failed attempt is tried again on the next reading.
func (s *Server) vehicleIdentity(ctx context.Context, sess *vehicle.Session) garage.Identity {
	if who, ok := s.gst.known(sess); ok {
		return who
	}
	s.gst.identMu.Lock()
	defer s.gst.identMu.Unlock()
	if who, ok := s.gst.known(sess); ok { // found while this one waited
		return who
	}
	var who garage.Identity
	ecus := sess.ECUs()
	if len(ecus) == 0 {
		return who
	}
	h := ecus[0].Handler()
	items, err := h.Identify(ctx)
	if err != nil {
		journal.Infof(s.journal, "app", "garage: the vehicle is not identified: %v", err)
		return who
	}
	if v := vinFromItems(items); v != "" {
		info := vin.Decode(v)
		title := info.Manufacturer
		if title == "" {
			title = info.WMI
		}
		if info.ModelYear > 0 {
			title += fmt.Sprintf(", %d", info.ModelYear)
		}
		who = garage.Identity{VIN: v, Title: i18n.T(title, title)}
	} else {
		// Without a VIN a partial or too general answer could put two
		// vehicles into one history: it is not kept, and the next reading
		// asks again.
		d := h.Describe()
		key, strong := unitKey(d, items)
		if !strong || incomplete(items) || ctx.Err() != nil {
			journal.Infof(s.journal, "app", "garage: the control unit did not tell enough to know the vehicle")
			return who
		}
		who = garage.Identity{Key: key, Title: i18n.T(d.Name, d.Name)}
	}
	s.gst.mu.Lock()
	s.gst.sess, s.gst.who = sess, who
	s.gst.mu.Unlock()
	return who
}

// garageRecord keeps what a control unit showed in the history. The
// worker does it after the answer to the interface, so the first
// identification of the vehicle does not hold up the codes; the time is
// taken now.
func (s *Server) garageRecord(sess *vehicle.Session, e *vehicle.ECUEntry, codes []dtc.DTC, cleared bool) {
	s.stMu.Lock()
	on := s.settings.Garage
	s.stMu.Unlock()
	if !on || sess == nil || e == nil {
		return
	}
	if sess.World() != nil && !s.gst.sim.Load() {
		return // the simulator is not one of the user's vehicles
	}
	d := e.Handler().Describe()
	ev := garageEvent{sess: sess, at: time.Now(), cleared: cleared,
		unit: garage.Unit{ID: e.ID, Key: unitRef(d), Name: d.Name, Role: d.Role}}
	ev.codes = make([]garage.Code, 0, len(codes))
	for _, c := range codes {
		ev.codes = append(ev.codes, garage.Code{Code: c.Code, Desc: c.Desc, Flags: c.Flags})
	}
	s.gst.qmu.Lock()
	defer s.gst.qmu.Unlock()
	if s.gst.closed || s.gst.queue == nil {
		return
	}
	select {
	case s.gst.queue <- ev:
	default:
		journal.Infof(s.journal, "app", "garage: too many readings at once; one is not kept")
	}
}

// startGarage starts the worker that keeps readings in the history.
func (s *Server) startGarage() {
	ctx, cancel := context.WithCancel(context.Background())
	s.gst.queue = make(chan garageEvent, 256)
	s.gst.stop = cancel
	s.gst.done = make(chan struct{})
	go s.garageWorker(ctx, s.gst.queue, s.gst.done)
}

func (s *Server) garageWorker(ctx context.Context, queue <-chan garageEvent, done chan<- struct{}) {
	defer close(done)
	for ev := range queue {
		ictx, cancel := context.WithTimeout(ctx, 30*time.Second)
		who := s.vehicleIdentity(ictx, ev.sess)
		cancel()
		if who.ID() == "" {
			continue
		}
		if err := s.garage.Record(who, ev.sess.Started, ev.sess.Adapter, ev.at, ev.unit, ev.codes, ev.cleared); err != nil {
			journal.Infof(s.journal, "app", "garage: %v", err)
		}
	}
}

// stopGarage keeps what is queued and stops the worker. A vehicle not yet
// identified is not waited for: its identification is cancelled.
func (s *Server) stopGarage() {
	s.gst.qmu.Lock()
	if s.gst.closed || s.gst.queue == nil {
		s.gst.qmu.Unlock()
		return
	}
	s.gst.closed = true
	close(s.gst.queue)
	s.gst.qmu.Unlock()
	s.gst.stop()
	select {
	case <-s.gst.done:
	case <-time.After(5 * time.Second):
	}
}

// garageCurrent is the vehicle of the current connection ("" when not
// known yet).
func (s *Server) garageCurrent() string {
	sess := s.mgr.session()
	if sess == nil {
		return ""
	}
	who, _ := s.gst.known(sess)
	return who.ID()
}

func (s *Server) apiGarage(w http.ResponseWriter, r *http.Request) {
	s.stMu.Lock()
	on := s.settings.Garage
	s.stMu.Unlock()
	list, err := s.garage.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]any{"enabled": on, "current": s.garageCurrent(), "vehicles": list})
}

func (s *Server) apiGarageVehicle(w http.ResponseWriter, r *http.Request) {
	v, err := s.garage.Get(r.PathValue("id"))
	if err != nil {
		writeGarageError(w, err)
		return
	}
	writeJSON(w, v)
}

func (s *Server) apiGarageRename(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.garage.Rename(r.PathValue("id"), in.Name); err != nil {
		writeGarageError(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) apiGarageDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.garage.Delete(r.PathValue("id")); err != nil {
		writeGarageError(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func writeGarageError(w http.ResponseWriter, err error) {
	if errors.Is(err, garage.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeError(w, http.StatusInternalServerError, err)
}
