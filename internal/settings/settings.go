// Package settings stores the user's preferences and keeps the program's
// data folder: "udt-data" next to the program, so the program and
// everything it saved travel together (a flash drive, a workshop laptop).
// Where that folder cannot be written, the user profile is used
// (%APPDATA%\udt on Windows, ~/.config/udt on Linux); -data or UDT_DATA
// choose any folder. See location.go.
package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vehicle"
)

// Settings are the persisted preferences.
type Settings struct {
	Language string `json:"language"` // "" = system, en, ru
	Theme    string `json:"theme"`    // auto, dark, light
	Units    string `json:"units"`    // metric, imperial
	// VehicleKind is what the user diagnoses: car (default), moto,
	// truck or machinery. It orders the connection choices and sets the
	// warning limits (a motorcycle revs far higher than a car, a truck
	// diesel far lower).
	VehicleKind string `json:"vehicleKind,omitempty"`
	Expert      bool   `json:"expert"`     // show raw/flash tools
	LogToFile   bool   `json:"logToFile"`  // journal to a file in logs/
	BridgeAddr  string `json:"bridgeAddr"` // ELM327 bridge listen address
	// BridgeWrites lets apps on the bridge write, run routines and
	// outputs; off by default, since anyone on the network can connect.
	BridgeWrites bool                `json:"bridgeWrites,omitempty"`
	Last         vehicle.Config      `json:"last"`        // last connection
	LiveParams   map[string][]string `json:"liveParams"`  // selected parameters per control unit description
	Gauges       map[string][]string `json:"gauges"`      // parameters on the gauges page per control unit description
	Window       bool                `json:"window"`      // open a desktop window (Windows) instead of the browser
	Alerts       bool                `json:"alerts"`      // warn about dangerous live values
	AlertSound   bool                `json:"alertSound"`  // with a sound
	Updates      bool                `json:"updates"`     // ask GitHub for a newer release at start
	SeenVersion  string              `json:"seenVersion"` // the release whose news were shown
	SkipVersion  string              `json:"skipVersion"` // a release the user chose not to be told about
	// Garage keeps the history of the vehicles diagnosed (garage.json).
	Garage bool `json:"garage"`
	// Accel keeps the acceleration timing results of the gauges page as
	// the interface writes them (the page's address changes every start,
	// so the browser's own storage would lose them).
	Accel json.RawMessage `json:"accel,omitempty"`

	fresh   bool   // no settings file existed: the first start
	damaged string // the unreadable settings file was kept here
}

var mu sync.Mutex

// Defaults returns the initial settings.
func Defaults() *Settings {
	return &Settings{Theme: "auto", Units: "metric", LogToFile: true, BridgeAddr: "0.0.0.0:35000", Window: true,
		Alerts: true, AlertSound: true, Updates: true, Garage: true,
		Last: vehicle.Config{Adapter: vehicle.AdapterSim, Profile: vehicle.ProfileRuAuto}, LiveParams: map[string][]string{},
		Gauges: map[string][]string{}}
}

// Load reads the settings (defaults when the file does not exist).
func Load() *Settings {
	mu.Lock()
	defer mu.Unlock()
	s := Defaults()
	path := filepath.Join(Dir(), "settings.json")
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, s); err != nil {
			// A damaged file (a power cut while saving on an old
			// version, a hand edit) is kept for the user to look at, and
			// the program starts with the defaults instead of failing.
			s = Defaults()
			s.damaged = path + ".damaged"
			_ = os.WriteFile(s.damaged, data, 0o644)
		}
	} else {
		s.fresh = os.IsNotExist(err)
	}
	if s.LiveParams == nil {
		s.LiveParams = map[string][]string{}
	}
	if s.Gauges == nil {
		s.Gauges = map[string][]string{}
	}
	return s
}

// Clone returns a deep copy: the maps and the connection options are not
// shared with the original.
func (s *Settings) Clone() Settings {
	c := *s
	c.LiveParams = cloneMap(s.LiveParams)
	c.Gauges = cloneMap(s.Gauges)
	c.Accel = append(json.RawMessage(nil), s.Accel...)
	if s.Last.DTR != nil {
		v := *s.Last.DTR
		c.Last.DTR = &v
	}
	if s.Last.RTS != nil {
		v := *s.Last.RTS
		c.Last.RTS = &v
	}
	return c
}

func cloneMap(m map[string][]string) map[string][]string {
	out := make(map[string][]string, len(m))
	for k, v := range m {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// Fresh reports the first start of the program: there were no settings
// to read.
func (s *Settings) Fresh() bool { return s.fresh }

// Damaged returns where an unreadable settings file was kept ("" when
// the file was fine).
func (s *Settings) Damaged() string { return s.damaged }

// Save writes the settings atomically.
func (s *Settings) Save() error {
	mu.Lock()
	defer mu.Unlock()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(Dir(), "settings.json.tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(Dir(), "settings.json"))
}
