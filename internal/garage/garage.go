// Package garage keeps the history of the vehicles diagnosed: for every
// connection, the trouble codes found in each control unit, whether they
// were cleared and which came back. The history is one file in the data
// folder (garage.json); it never leaves the computer.
//
// A vehicle is known by its VIN. A control unit that does not tell the VIN
// (Микас, Январь, old K-Line units) is known by what it tells about itself
// instead, so two cars with the same unit and software share one entry.
package garage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// Limits keep the file small: the oldest visits and the vehicles not
// seen for the longest time go first.
const (
	MaxVehicles = 500
	MaxVisits   = 100
	MaxCodes    = 200
	maxName     = 80
)

// Code is a trouble code as it was read.
type Code struct {
	Code  string    `json:"code"`
	Desc  i18n.Text `json:"desc,omitempty"`
	Flags []string  `json:"flags,omitempty"`
}

// Unit is what one control unit showed during a visit.
type Unit struct {
	ID string `json:"id"` // the control unit's id in the connection
	// Key is the same on every visit (name and address): ids are given in
	// the order units are found, which may change from one visit to the
	// next.
	Key  string    `json:"key,omitempty"`
	Name string    `json:"name"`
	Role i18n.Text `json:"role,omitempty"`
	// Found are the codes read before any clearing (all reads together).
	Found []Code    `json:"found"`
	Read  time.Time `json:"read,omitempty"`
	// Cleared is when the codes were cleared; Rechecked tells that they
	// were read again after that, and After are the codes that read
	// showed (the faults still there).
	Cleared   time.Time `json:"cleared,omitempty"`
	Rechecked bool      `json:"rechecked,omitempty"`
	After     []Code    `json:"after,omitempty"`
}

// Visit is one connection to the vehicle.
type Visit struct {
	Start   time.Time `json:"start"`
	Last    time.Time `json:"last"`
	Adapter string    `json:"adapter,omitempty"`
	Units   []*Unit   `json:"units"`
}

// Vehicle is one car (or the cars sharing a control unit, when there is
// no VIN).
type Vehicle struct {
	ID     string    `json:"id"`
	VIN    string    `json:"vin,omitempty"`
	Name   string    `json:"name,omitempty"` // given by the user
	Title  i18n.Text `json:"title"`          // from the VIN or the control unit
	First  time.Time `json:"first"`
	Last   time.Time `json:"last"`
	Visits []*Visit  `json:"visits"`
}

// Summary is a vehicle in the list.
type Summary struct {
	ID     string    `json:"id"`
	VIN    string    `json:"vin,omitempty"`
	Name   string    `json:"name,omitempty"`
	Title  i18n.Text `json:"title"`
	First  time.Time `json:"first"`
	Last   time.Time `json:"last"`
	Visits int       `json:"visits"`
	// Codes are the codes found on the last visit, Cleared tells whether
	// they were cleared then.
	Codes   []string `json:"codes"`
	Cleared bool     `json:"cleared,omitempty"`
}

// Identity tells one vehicle from another.
type Identity struct {
	VIN   string    // when the vehicle tells it
	Key   string    // what the control unit tells about itself, without a VIN
	Title i18n.Text // what to call it
}

// ID is the vehicle's id in the history ("" when the identity is empty).
func (id Identity) ID() string {
	if id.VIN != "" {
		return "vin-" + strings.ToUpper(id.VIN)
	}
	if id.Key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id.Key))
	return "ecu-" + hex.EncodeToString(sum[:6])
}

// ErrNotFound is returned for an unknown vehicle.
var ErrNotFound = errors.New("no such vehicle in the garage")

// Store is the history file.
type Store struct {
	mu       sync.Mutex
	path     string
	loaded   bool
	vehicles []*Vehicle
	now      func() time.Time
}

// Open returns the history kept in the file at path; the file is read on
// first use.
func Open(path string) *Store {
	return &Store{path: path, now: time.Now}
}

// load reads the file once. A missing file is an empty history; a file
// that can not be read now (locked by another program) is tried again on
// the next use, so the history in it is never written over.
func (st *Store) load() error {
	if st.loaded {
		return nil
	}
	data, err := os.ReadFile(st.path)
	if errors.Is(err, fs.ErrNotExist) {
		st.loaded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("the garage file can not be read: %w", err)
	}
	st.loaded = true
	var f struct {
		Vehicles []*Vehicle `json:"vehicles"`
	}
	if json.Unmarshal(data, &f) != nil {
		// A damaged file is kept for the user and a new one started.
		_ = os.Rename(st.path, st.path+".damaged")
		return nil
	}
	st.vehicles = f.Vehicles
	return nil
}

func (st *Store) save() error {
	data, err := json.MarshalIndent(map[string]any{"vehicles": st.vehicles}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o755); err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}

func (st *Store) find(id string) *Vehicle {
	for _, v := range st.vehicles {
		if v.ID == id {
			return v
		}
	}
	return nil
}

// Record keeps the codes a control unit showed at the time at during the
// visit that began at start. cleared records a clearing instead of a
// reading (codes is then ignored). Events must come in the order they
// happened.
func (st *Store) Record(who Identity, start time.Time, adapter string, at time.Time, unit Unit, codes []Code, cleared bool) error {
	id := who.ID()
	if id == "" {
		return errors.New("the vehicle is not known")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.load(); err != nil {
		return err
	}
	now := at
	if now.IsZero() {
		now = st.now()
	}
	v := st.find(id)
	if v == nil {
		v = &Vehicle{ID: id, VIN: strings.ToUpper(who.VIN), First: now}
		st.vehicles = append(st.vehicles, v)
	}
	if len(who.Title) > 0 {
		v.Title = who.Title
	}
	v.Last = now

	var visit *Visit
	for _, x := range v.Visits {
		if x.Start.Equal(start) {
			visit = x
			break
		}
	}
	if visit == nil {
		visit = &Visit{Start: start, Adapter: adapter}
		v.Visits = append(v.Visits, visit)
		sort.SliceStable(v.Visits, func(i, j int) bool { return v.Visits[i].Start.Before(v.Visits[j].Start) })
		if n := len(v.Visits); n > MaxVisits {
			v.Visits = append([]*Visit(nil), v.Visits[n-MaxVisits:]...)
		}
	}
	visit.Last = now

	var u *Unit
	for _, x := range visit.Units {
		if (unit.Key != "" && x.Key == unit.Key) || (unit.Key == "" && x.ID == unit.ID) {
			u = x
			break
		}
	}
	if u == nil {
		u = &Unit{ID: unit.ID, Key: unit.Key, Found: []Code{}}
		visit.Units = append(visit.Units, u)
	}
	u.ID, u.Name, u.Role = unit.ID, unit.Name, unit.Role
	if len(codes) > MaxCodes {
		codes = codes[:MaxCodes]
	}
	switch {
	case cleared:
		u.Cleared, u.Rechecked, u.After = now, false, nil
	case u.Cleared.IsZero():
		u.Read = now
		u.Found = merge(u.Found, codes)
	default:
		u.Read, u.Rechecked = now, true
		u.After = append([]Code{}, codes...)
	}

	if len(st.vehicles) > MaxVehicles {
		sort.SliceStable(st.vehicles, func(i, j int) bool { return st.vehicles[i].Last.After(st.vehicles[j].Last) })
		st.vehicles = st.vehicles[:MaxVehicles]
	}
	return st.save()
}

// merge adds codes to a list, a code read again replacing its older copy.
func merge(list, codes []Code) []Code {
	out := append([]Code{}, list...)
	for _, c := range codes {
		replaced := false
		for i := range out {
			if out[i].Code == c.Code {
				out[i], replaced = c, true
				break
			}
		}
		if !replaced && len(out) < MaxCodes {
			out = append(out, c)
		}
	}
	return out
}

// List returns the vehicles, the one seen last first.
func (st *Store) List() ([]Summary, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.load(); err != nil {
		return nil, err
	}
	out := make([]Summary, 0, len(st.vehicles))
	for _, v := range st.vehicles {
		s := Summary{ID: v.ID, VIN: v.VIN, Name: v.Name, Title: v.Title, First: v.First, Last: v.Last, Visits: len(v.Visits), Codes: []string{}}
		if n := len(v.Visits); n > 0 {
			seen := map[string]bool{}
			for _, u := range v.Visits[n-1].Units {
				for _, c := range u.Found {
					if !seen[c.Code] {
						seen[c.Code] = true
						s.Codes = append(s.Codes, c.Code)
					}
				}
				if !u.Cleared.IsZero() {
					s.Cleared = true
				}
			}
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Last.After(out[j].Last) })
	return out, nil
}

// Get returns a copy of a vehicle with its visits, the latest first.
func (st *Store) Get(id string) (*Vehicle, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.load(); err != nil {
		return nil, err
	}
	v := st.find(id)
	if v == nil {
		return nil, ErrNotFound
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var c Vehicle
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	for i, j := 0, len(c.Visits)-1; i < j; i, j = i+1, j-1 {
		c.Visits[i], c.Visits[j] = c.Visits[j], c.Visits[i]
	}
	if c.Visits == nil {
		c.Visits = []*Visit{}
	}
	return &c, nil
}

// Rename gives a vehicle a name of the user's choice ("" removes it).
func (st *Store) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > maxName {
		name = string(r[:maxName])
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.load(); err != nil {
		return err
	}
	v := st.find(id)
	if v == nil {
		return ErrNotFound
	}
	v.Name = name
	return st.save()
}

// Delete removes a vehicle and its history.
func (st *Store) Delete(id string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.load(); err != nil {
		return err
	}
	for i, v := range st.vehicles {
		if v.ID == id {
			st.vehicles = append(st.vehicles[:i], st.vehicles[i+1:]...)
			return st.save()
		}
	}
	return ErrNotFound
}
