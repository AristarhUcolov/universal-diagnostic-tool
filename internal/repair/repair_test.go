package repair

import (
	"fmt"
	"strings"
	"testing"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// TestHints checks the advice file: every entry complete in both
// languages, known severities, unique ids, the general advice last.
func TestHints(t *testing.T) {
	sev := map[string]bool{"stop": true, "soon": true, "info": true}
	seen := map[string]bool{}
	both := func(id, field string, x i18n.Text) {
		if x["en"] == "" || x["ru"] == "" {
			t.Errorf("%s %s: needs en and ru, got %v", id, field, x)
		}
	}
	hs := All()
	if len(hs) < 20 {
		t.Fatalf("only %d hints", len(hs))
	}
	for _, h := range hs {
		if seen[h.ID] {
			t.Errorf("%s: duplicate id", h.ID)
		}
		seen[h.ID] = true
		if !sev[h.Severity] {
			t.Errorf("%s: severity %q", h.ID, h.Severity)
		}
		both(h.ID, "title", h.Title)
		both(h.ID, "what", h.What)
		both(h.ID, "symptoms", h.Symptoms)
		if len(h.Causes) == 0 || len(h.Checks) == 0 {
			t.Errorf("%s: needs causes and checks", h.ID)
		}
		for _, c := range append(append([]i18n.Text{}, h.Causes...), h.Checks...) {
			both(h.ID, "item", c)
		}
	}
	if last := hs[len(hs)-1].ID; last != "generic" {
		t.Errorf("the last entry is %q, want the general advice", last)
	}
}

// TestRules checks the matching tables: every SAE range, keyword rule
// and fallback of Match points to advice that exists, the ranges are
// well formed and none is hidden by the ones before it, and every piece
// of advice is used by some rule.
func TestRules(t *testing.T) {
	used := map[string]bool{}
	for i, r := range saeRanges {
		name := fmt.Sprintf("range %c%04X-%c%04X", r.letter, r.lo, r.letter, r.hi)
		if Get(r.id) == nil {
			t.Errorf("%s points to unknown hint %q", name, r.id)
		}
		used[r.id] = true
		if strings.IndexByte("PCB", r.letter) < 0 || r.lo > r.hi || r.lo < 0 || r.hi > 0x3FFF {
			t.Errorf("%s: not a valid range of SAE codes", name)
			continue
		}
		// The first match wins: a range whose codes are all taken by
		// earlier entries is never used.
		hidden := true
		for n := r.lo; n <= r.hi && hidden; n++ {
			hidden = false
			for _, p := range saeRanges[:i] {
				if p.letter == r.letter && n >= p.lo && n <= p.hi {
					hidden = true
					break
				}
			}
		}
		if hidden {
			t.Errorf("%s (%s) is hidden by earlier ranges", name, r.id)
		}
	}
	for _, k := range keywords {
		if Get(k.id) == nil {
			t.Errorf("keyword rule %s points to unknown hint %q", k.re, k.id)
		}
		used[k.id] = true
	}
	// The fallbacks of Match for codes without a description.
	for _, code := range []string{"U0100", "B1234", "C1234", "P1234", "123"} {
		id := Match(code, nil)
		if Get(id) == nil {
			t.Errorf("%s: fallback %q has no advice", code, id)
		}
		used[id] = true
	}
	for _, h := range All() {
		if !used[h.ID] {
			t.Errorf("advice %q is not used by any rule", h.ID)
		}
	}
}

func TestMatch(t *testing.T) {
	db := dtc.Default()
	cases := []struct{ code, family, want string }{
		{"P0130", "", "o2"},
		{"P0135", "", "o2heater"},
		{"P0171", "", "lean"},
		{"P0301", "", "misfire"},
		{"P0335", "", "ckp"},
		{"P0505", "", "iac"},
		{"P0562", "", "voltage"},
		{"U0100", "", "network"},
		{"P0118", "", "ect"},
		{"P0011", "", "vvt"},          // camshaft timing over-advanced
		{"P0016", "", "vvt"},          // crankshaft/camshaft correlation: timing, not a sensor
		{"P0087", "", "fuelpressure"}, // rail pressure too low
		{"P0180", "", "fueltemp"},
		{"P0170", "", "fueltrim"},
		{"P0218", "", "transmission"}, // transmission fluid over temperature
		{"P0234", "", "turbo"},        // overboost
		{"P0299", "", "turbo"},        // underboost
		{"P0317", "", "roughroad"},
		{"P0380", "", "glowplug"},
		{"P0410", "", "secair"},
		{"P0460", "", "fuellevel"},
		{"P0524", "", "oilpressure"},
		{"P0530", "", "aircon"},
		{"P0550", "", "steering"},
		{"P0555", "", "vacuum"}, // brake booster pressure sensor
		{"P0564", "", "cruise"},
		{"P0571", "", "brakeswitch"},
		{"P0620", "", "charging"},
		{"P0641", "", "ref5v"},
		{"P0700", "", "transmission"},
		{"P0A80", "", "hybrid"},
		{"P2002", "", "dpf"},
		{"P2004", "", "flaps"},
		{"P2047", "", "scr"}, // reductant injector
		{"P20EE", "", "scr"}, // SCR efficiency, not in the code tables yet
		{"P2135", "", "ethrottle"},
		{"P2181", "", "thermostat"}, // cooling system performance
		{"P2200", "", "nox"},
		{"P2264", "", "waterinfuel"},
		{"P250A", "", "oillevel"},
		{"P2530", "", "switch"}, // ignition switch, not the ignition coil
		{"P2556", "", "coolant"},
		{"P3400", "", "cyldeact"},
		{"B0001", "", "airbag"},
		{"C0021", "", "vacuum"}, // brake booster performance
		{"C0035", "", "abs"},    // wheel speed sensor
		{"C0077", "", "tpms"},
		{"035", dtc.FamilyGazMikas, "o2"},            // Микас: low signal of the oxygen sensor
		{"175", dtc.FamilyGazMikas, "evap"},          // Микас: canister valve circuit
		{"071", dtc.FamilyGazMikas, "iac"},           // low idle speed, not the crankshaft sensor
		{"062", dtc.FamilyGazMikas, "ecu"},           // the three codes of a real Микас-5.47:
		{"182", dtc.FamilyGazMikas, "mil"},           // RAM, the lamp circuit
		{"168", dtc.FamilyGazMikas, "fuelpump"},      // and the fuel pump relay circuit
		{"177", dtc.FamilyGazMikas, "outputcircuit"}, // short to battery in the main relay circuit
		{"099", dtc.FamilyGazMikas, "coil"},          // ignition high-voltage stage
		{"025", dtc.FamilyGazMikas, "voltage"},
		{"029", dtc.FamilyGazMikas, "ckp"},      // crankshaft sensor connected the wrong way round
		{"047", dtc.FamilyGazMikas, "steering"}, // power steering sensor
		{"P1606", dtc.FamilyRuKWP, "roughroad"},
		{"P1612", dtc.FamilyRuR83, "ecu"}, // processor reset
		{"00513", dtc.FamilyVAG, "ckp"},   // engine speed sender G28
		{"01312", dtc.FamilyVAG, "network"},
		{"64", dtc.FamilyKawasaki, "secair"}, // air switching valve
		{"31", dtc.FamilyKawasaki, "tipover"},
		{"54-1", dtc.FamilyHonda, "tipover"}, // bank angle sensor, not the battery voltage
		{"7-2", dtc.FamilyHonda, "ect"},
		{"11-1", dtc.FamilyHonda, "vss"},
		{"33-2", dtc.FamilyHonda, "ecu"},
	}
	for _, c := range cases {
		var desc i18n.Text
		if c.family != "" {
			if txt, _, ok := db.Describe(c.code, c.family); ok {
				desc = txt
			}
		}
		if got := Match(c.code, desc); got != c.want {
			t.Errorf("%s: %s, want %s (description %v)", c.code, got, c.want, desc)
		}
	}

	// Descriptions that do not come from the code tables: J1939 trouble
	// codes are described by the name of their SPN, unknown SAE codes by
	// their system.
	named := []struct {
		code string
		desc i18n.Text
		want string
	}{
		{"SPN 100 FMI 1", i18n.T("Engine oil pressure", "Давление моторного масла"), "oilpressure"},
		{"SPN 102 FMI 18", i18n.T("Boost pressure", "Давление наддува"), "turbo"},
		{"SPN 3251 FMI 0", i18n.T("DPF differential pressure", "Перепад давления на сажевом фильтре"), "dpf"},
		{"SPN 3216 FMI 2", i18n.T("Aftertreatment intake NOx", "NOx на входе нейтрализатора"), "nox"},
		{"SPN 4364 FMI 18", i18n.T("SCR conversion efficiency", "Эффективность SCR"), "scr"},
		{"SPN 639 FMI 14", i18n.T("J1939 network #1", "Сеть J1939 #1"), "network"},
		{"SPN 4229 FMI 5", i18n.T("Retarder electromagnetic coil 1", "Электромагнитный ретардер: катушка 1"), "generic"},
		{"P1700", dtc.SystemOf("P1700"), "transmission"},
		{"B1234", dtc.SystemOf("B1234"), "body"},
		{"C1234", dtc.SystemOf("C1234"), "chassis"},
	}
	for _, c := range named {
		if got := Match(c.code, c.desc); got != c.want {
			t.Errorf("%s (%s): %s, want %s", c.code, c.desc.Get("en"), got, c.want)
		}
	}

	// Without a description, body and chassis codes get the advice of
	// their area and other unknown codes the general advice.
	for code, want := range map[string]string{"B1234": "body", "C1234": "chassis", "P1234": "generic", "U3000": "network"} {
		if got := Match(code, nil); got != want {
			t.Errorf("%s without description: %s, want %s", code, got, want)
		}
	}
}

// TestCoverage reports how many described codes get specific advice,
// so a regression in the ranges or the keyword rules shows up. Families
// not listed in minPercent are only reported.
func TestCoverage(t *testing.T) {
	minPercent := map[string]int{
		dtc.FamilySAE:      98,
		dtc.FamilyGazMikas: 90,
		dtc.FamilyRuKWP:    90,
		dtc.FamilyRuR83:    75,
		dtc.FamilyVAG:      80,
		dtc.FamilyKawasaki: 80,
		dtc.FamilyHonda:    90,
	}
	db := dtc.Default()
	for _, fam := range db.Families() {
		total, specific := 0, 0
		for _, code := range db.Codes(fam) {
			txt, _, _ := db.Describe(code, fam)
			total++
			if Match(code, txt) != "generic" {
				specific++
			}
		}
		t.Logf("%s: %d of %d codes have specific advice", fam, specific, total)
		if p, ok := minPercent[fam]; ok && total > 0 && specific*100 < total*p {
			t.Errorf("%s: only %d of %d codes have specific advice, want at least %d%%", fam, specific, total, p)
		}
	}
}
