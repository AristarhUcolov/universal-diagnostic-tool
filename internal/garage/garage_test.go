package garage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

func codes(list ...string) []Code {
	out := []Code{}
	for _, c := range list {
		out = append(out, Code{Code: c, Desc: i18n.T("desc "+c, "описание "+c), Flags: []string{"confirmed"}})
	}
	return out
}

func names(list []Code) string {
	var s []string
	for _, c := range list {
		s = append(s, c.Code)
	}
	return strings.Join(s, ",")
}

func listOf(t *testing.T, st *Store) []Summary {
	t.Helper()
	list, err := st.List()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// clock moves on a minute at every call.
func clock() func() time.Time {
	t := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	return func() time.Time { t = t.Add(time.Minute); return t }
}

func TestIdentity(t *testing.T) {
	a := Identity{VIN: "xth31100041234567"}
	if a.ID() != "vin-XTH31100041234567" {
		t.Errorf("VIN id %q", a.ID())
	}
	b := Identity{Key: "Микас-7.1|program=1|data=2"}
	c := Identity{Key: "Микас-7.1|program=1|data=3"}
	if !strings.HasPrefix(b.ID(), "ecu-") || b.ID() == c.ID() || b.ID() != (Identity{Key: b.Key}).ID() {
		t.Errorf("unit ids %q %q", b.ID(), c.ID())
	}
	if (Identity{}).ID() != "" {
		t.Error("an empty identity has an id")
	}
}

func TestRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "garage.json")
	st := Open(path)
	st.now = clock()
	car := Identity{VIN: "XTH31100041234567", Title: i18n.T("GAZ, 2004", "ГАЗ, 2004")}
	engine := Unit{ID: "obd", Name: "OBD-II"}
	abs := Unit{ID: "7B0", Name: "ABS-ESP", Role: i18n.T("ABS", "АБС")}
	first := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	// The first visit: two reads of the engine, the ABS, a clearing and
	// the code that came back.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.Record(car, first, "Simulator", time.Time{}, engine, codes("P0134"), false))
	must(st.Record(car, first, "Simulator", time.Time{}, engine, codes("P0134", "P0443"), false))
	must(st.Record(car, first, "Simulator", time.Time{}, abs, codes("C0031"), false))
	must(st.Record(car, first, "Simulator", time.Time{}, engine, nil, true))
	must(st.Record(car, first, "Simulator", time.Time{}, engine, codes("P0443"), false))

	v, err := st.Get(car.ID())
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Visits) != 1 || len(v.Visits[0].Units) != 2 {
		t.Fatalf("visits %+v", v.Visits)
	}
	e := v.Visits[0].Units[0]
	if names(e.Found) != "P0134,P0443" || e.Cleared.IsZero() || !e.Rechecked || names(e.After) != "P0443" {
		t.Errorf("engine: found %s, cleared %v, rechecked %v, after %s", names(e.Found), e.Cleared, e.Rechecked, names(e.After))
	}
	if v.Visits[0].Adapter != "Simulator" || v.Title.Get("ru") != "ГАЗ, 2004" {
		t.Errorf("visit %+v, title %v", v.Visits[0], v.Title)
	}

	// A second connection is a second visit, shown first.
	second := first.Add(24 * time.Hour)
	must(st.Record(car, second, "ELM327", time.Time{}, engine, codes("P0443"), false))
	// Another car without a VIN.
	volga := Identity{Key: "Микас-7.1|program=X", Title: i18n.T("Mikas-7.1", "Микас-7.1")}
	must(st.Record(volga, second, "KKL", time.Time{}, Unit{ID: "mikas", Name: "Микас-7.1"}, codes("053"), false))

	v, _ = st.Get(car.ID())
	if len(v.Visits) != 2 || !v.Visits[0].Start.Equal(second) {
		t.Fatalf("second visit: %d visits, first shown %v", len(v.Visits), v.Visits[0].Start)
	}
	list := listOf(t, st)
	if len(list) != 2 || list[0].ID != volga.ID() || list[1].Visits != 2 || strings.Join(list[1].Codes, ",") != "P0443" {
		t.Fatalf("list %+v", list)
	}

	// The file survives a restart; a name and a deletion are kept.
	again := Open(path)
	if err := again.Rename(car.ID(), "  Волга отца  "); err != nil {
		t.Fatal(err)
	}
	if err := again.Delete(volga.ID()); err != nil {
		t.Fatal(err)
	}
	if again.Delete("vin-NOSUCH") != ErrNotFound || again.Rename("vin-NOSUCH", "x") != ErrNotFound {
		t.Error("unknown vehicles are not reported")
	}
	third := Open(path)
	list = listOf(t, third)
	if len(list) != 1 || list[0].Name != "Волга отца" || list[0].Visits != 2 {
		t.Fatalf("after a restart: %+v", list)
	}
	if _, err := third.Get("vin-NOSUCH"); err != ErrNotFound {
		t.Errorf("get unknown: %v", err)
	}
}

func TestLimits(t *testing.T) {
	st := Open(filepath.Join(t.TempDir(), "garage.json"))
	st.now = clock()
	car := Identity{VIN: "1HGCM82633A004352"}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < MaxVisits+5; i++ {
		if err := st.Record(car, start.Add(time.Duration(i)*time.Hour), "", time.Time{}, Unit{ID: "obd"}, codes("P0300"), false); err != nil {
			t.Fatal(err)
		}
	}
	v, _ := st.Get(car.ID())
	if len(v.Visits) != MaxVisits {
		t.Fatalf("%d visits kept, want %d", len(v.Visits), MaxVisits)
	}
	// The latest visits stay.
	if want := start.Add(time.Duration(MaxVisits+4) * time.Hour); !v.Visits[0].Start.Equal(want) {
		t.Errorf("latest visit %v, want %v", v.Visits[0].Start, want)
	}
	many := make([]string, MaxCodes+10)
	for i := range many {
		many[i] = fmt.Sprintf("P%04d", i)
	}
	if err := st.Record(car, start, "", time.Time{}, Unit{ID: "big"}, codes(many...), false); err != nil {
		t.Fatal(err)
	}
	v, _ = st.Get(car.ID())
	for _, visit := range v.Visits {
		for _, u := range visit.Units {
			if len(u.Found) > MaxCodes {
				t.Errorf("unit %s keeps %d codes", u.ID, len(u.Found))
			}
		}
	}
}

func TestDamagedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "garage.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := Open(path)
	if n := len(listOf(t, st)); n != 0 {
		t.Fatalf("%d vehicles from a damaged file", n)
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Errorf("the damaged file was not kept: %v", err)
	}
	if err := st.Record(Identity{VIN: "1HGCM82633A004352"}, time.Now(), "", time.Time{}, Unit{ID: "obd"}, codes("P0420"), false); err != nil {
		t.Fatal(err)
	}
	if n := len(listOf(t, Open(path))); n != 1 {
		t.Errorf("a new history was not started: %d vehicles", n)
	}
}

// TestEventsAndKeys records events with the times they happened and
// knows a unit by its key, whatever id the connection gave it.
func TestEventsAndKeys(t *testing.T) {
	st := Open(filepath.Join(t.TempDir(), "garage.json"))
	st.now = clock()
	car := Identity{VIN: "XTH31100041234567"}
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	at := func(sec int) time.Time { return start.Add(time.Duration(sec) * time.Second) }
	abs := func(id string) Unit { return Unit{ID: id, Key: "ABS@7B0", Name: "ABS"} }
	for _, e := range []struct {
		when    int
		unit    Unit
		codes   []Code
		cleared bool
	}{
		{1, abs("e2"), codes("C0031"), false},
		{2, abs("e3"), nil, true},
		{3, abs("e3"), codes(), false}, // read again after clearing: nothing came back
	} {
		if err := st.Record(car, start, "", at(e.when), e.unit, e.codes, e.cleared); err != nil {
			t.Fatal(err)
		}
	}
	v, err := st.Get(car.ID())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(v.Visits[0].Units); n != 1 {
		t.Fatalf("one unit under two ids makes %d units", n)
	}
	u := v.Visits[0].Units[0]
	if u.ID != "e3" || !u.Cleared.Equal(at(2)) || !u.Read.Equal(at(3)) || !u.Rechecked || len(u.After) != 0 || names(u.Found) != "C0031" {
		t.Errorf("unit %+v", u)
	}
	if !v.Last.Equal(at(3)) || !v.First.Equal(at(1)) {
		t.Errorf("first %v, last %v", v.First, v.Last)
	}
	// A new clearing forgets the earlier check.
	if err := st.Record(car, start, "", at(4), abs("e3"), nil, true); err != nil {
		t.Fatal(err)
	}
	v, _ = st.Get(car.ID())
	if u = v.Visits[0].Units[0]; u.Rechecked || !u.Cleared.Equal(at(4)) {
		t.Errorf("after the second clearing: %+v", u)
	}
}

// TestUnreadableFile makes sure a history that can not be read for a
// moment (another program holds the file) is not written over.
func TestUnreadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "garage.json")
	if err := os.Mkdir(path, 0o755); err != nil { // reading a folder fails
		t.Fatal(err)
	}
	st := Open(path)
	car := Identity{VIN: "1HGCM82633A004352"}
	if err := st.Record(car, time.Now(), "", time.Time{}, Unit{ID: "obd"}, codes("P0420"), false); err == nil {
		t.Fatal("a history that can not be read is written over")
	}
	if _, err := st.List(); err == nil {
		t.Error("the list hides the error")
	}
	// Once the file can be read, its history is there and kept.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	old := Open(path)
	if err := old.Record(Identity{VIN: "XTH31100041234567"}, time.Now(), "", time.Time{}, Unit{ID: "obd"}, codes("P0300"), false); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(car, time.Now(), "", time.Time{}, Unit{ID: "obd"}, codes("P0420"), false); err != nil {
		t.Fatal(err)
	}
	if n := len(listOf(t, Open(path))); n != 2 {
		t.Errorf("%d vehicles, want the old one and the new one", n)
	}
}
