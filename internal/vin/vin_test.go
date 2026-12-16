package vin

import (
	"bufio"
	"regexp"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// withCheck puts the computed check digit into position 9.
func withCheck(v string) string {
	c, ok := CheckDigit(v)
	if !ok {
		panic(v)
	}
	return v[:8] + string(c) + v[9:]
}

func TestCheckDigit(t *testing.T) {
	// The worked example of 49 CFR 565 and other published VINs.
	for _, v := range []string{
		"1M8GDM9AXKP042788", // the textbook example: check digit X
		"11111111111111111", // the classic all-ones VIN is valid
		"1HGCM82633A004352",
		withCheck("5YJ3E1EA0KF317000"),
	} {
		got, ok := CheckDigit(v)
		if !ok || got != v[8] {
			t.Errorf("%s: check digit %c, want %c", v, got, v[8])
		}
	}
	if _, ok := CheckDigit("1HGCM82633A00435"); ok {
		t.Error("16 characters must not compute")
	}
}

func TestDecodeNorthAmerica(t *testing.T) {
	in := decodeAt("1hgcm82633a004352", now)
	if !in.Valid || in.Check != CheckValid || !in.CheckRequired {
		t.Fatalf("valid Honda VIN: %+v", in)
	}
	if in.Manufacturer != "Honda USA" || in.Country.Get("en") != "United States" {
		t.Errorf("maker/country: %q %q", in.Manufacturer, in.Country.Get("en"))
	}
	// position 7 is a digit: 1980–2009, so "3" is 2003, not 2033.
	if in.ModelYear != 2003 || !in.YearSure {
		t.Errorf("model year %d sure=%v, want 2003", in.ModelYear, in.YearSure)
	}
	bad := decodeAt("1HGCM82643A004352", now)
	if bad.Check != CheckInvalid || len(bad.Problems) == 0 {
		t.Errorf("mistyped VIN must fail the check digit: %+v", bad)
	}
	// Letter in position 7: 2010–2039.
	tesla := decodeAt(withCheck("5YJ3E1EA0KF317000"), now)
	if tesla.ModelYear != 2019 || tesla.Check != CheckValid {
		t.Errorf("Tesla model year %d, want 2019", tesla.ModelYear)
	}
	// A pickup is a light truck: the rule applies.
	ram := decodeAt(withCheck("1C6SRFFT0LN100000"), now)
	if ram.Kind != "light-truck" || ram.ModelYear != 2020 || !ram.YearSure {
		t.Errorf("Ram pickup: kind %q year %d sure=%v", ram.Kind, ram.ModelYear, ram.YearSure)
	}
	// Heavy trucks are not bound by the position 7 rule: "B" can be 1981
	// or 2011 and the year is not sure.
	fl := decodeAt(withCheck("1FUJGLDR0BL000000"), now)
	if fl.Kind != "truck" || fl.YearSure || len(fl.Years) != 2 {
		t.Errorf("Freightliner: kind %q years %v sure=%v", fl.Kind, fl.Years, fl.YearSure)
	}
}

func TestDecodeRussian(t *testing.T) {
	// A Lada VIN: no check digit required, year character at position 10.
	in := decodeAt("XTA21099043456789", now)
	if !in.Valid || in.Manufacturer != "Lada (AvtoVAZ)" {
		t.Fatalf("Lada: %+v", in)
	}
	if in.Country.Get("ru") != "Россия / бывший СССР" || in.Region.Get("en") != "Europe" {
		t.Errorf("country %v region %v", in.Country, in.Region)
	}
	if in.CheckRequired || in.Check == CheckInvalid && len(in.Problems) > 0 {
		t.Errorf("a Russian VIN must not be failed for its check digit: %+v", in.Problems)
	}
	if in.ModelYear != 2004 || in.YearSure {
		t.Errorf("year %d sure=%v, want 2004 unsure", in.ModelYear, in.YearSure)
	}
	gaz := decodeAt("X9631100071234567", now)
	if gaz.Manufacturer != "GAZ" || gaz.Country.Get("en") != "Russia" {
		t.Errorf("GAZ: %q %v", gaz.Manufacturer, gaz.Country)
	}
}

func TestProblems(t *testing.T) {
	in := decodeAt("WVWZZZ1KZ6O123456", now)
	if in.Valid || len(in.Problems) == 0 {
		t.Fatalf("O is not allowed: %+v", in)
	}
	if !strings.Contains(in.Problems[0].Get("en"), "position 11") {
		t.Errorf("problem text: %s", in.Problems[0].Get("en"))
	}
	short := decodeAt("WVWZZZ1K", now)
	if short.Valid || short.Manufacturer != "Volkswagen" || short.Country.Get("en") != "Germany" {
		t.Errorf("a short VIN still names the maker: %+v", short)
	}
	if d := decodeAt("", now); d.Valid || len(d.Problems) == 0 {
		t.Error("empty VIN must be invalid")
	}
}

func TestYears(t *testing.T) {
	if y := Years('A', now); len(y) != 2 || y[0] != 2010 || y[1] != 1980 {
		t.Errorf("A: %v", y)
	}
	if y := Years('Y', now); len(y) != 1 || y[0] != 2000 {
		t.Errorf("Y in 2026: %v (2030 is still in the future)", y)
	}
	if y := Years('U', now); y != nil {
		t.Errorf("U is not a year character: %v", y)
	}
	if y := Years('T', now); len(y) != 2 || y[0] != 2026 {
		t.Errorf("T: %v", y)
	}
}

func TestSmallMaker(t *testing.T) {
	in := decodeAt("X89ABCDEF12345678", now)
	if !in.SmallMaker || in.MakerCode != "X89345" {
		t.Errorf("small maker: %+v", in)
	}
}

// TestWMITable checks the manufacturer table line by line.
func TestWMITable(t *testing.T) {
	data, err := dataFS.ReadFile("data/wmi.txt")
	if err != nil {
		t.Fatal(err)
	}
	code := regexp.MustCompile(`^[A-HJ-NPR-Z0-9]{3}([A-HJ-NPR-Z0-9]{3})?$`)
	kinds := map[string]bool{"": true, "car": true, "light-truck": true, "moto": true, "truck": true, "bus": true, "agri": true, "trailer": true}
	seen := map[string]int{}
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p := strings.Split(line, "|")
		if len(p) != 3 {
			t.Errorf("line %d: want \"WMI | Manufacturer | kind\": %q", n, line)
			continue
		}
		w, name, kind := strings.TrimSpace(p[0]), strings.TrimSpace(p[1]), strings.TrimSpace(p[2])
		if !code.MatchString(w) {
			t.Errorf("line %d: %q is not a WMI", n, w)
		}
		if name == "" {
			t.Errorf("line %d: %s has no name", n, w)
		}
		if !kinds[kind] {
			t.Errorf("line %d: unknown kind %q", n, kind)
		}
		if prev, dup := seen[w]; dup {
			t.Errorf("line %d: %s is already on line %d", n, w, prev)
		}
		seen[w] = n
	}
	if Manufacturers() < 150 {
		t.Errorf("only %d manufacturers", Manufacturers())
	}
}
