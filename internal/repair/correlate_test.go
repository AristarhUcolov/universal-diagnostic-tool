package repair

import (
	"slices"
	"strings"
	"testing"
)

func TestCorrelate(t *testing.T) {
	cases := []struct {
		codes []string
		want  []string // finding ids, in rule order
	}{
		{[]string{"P0171", "P0174"}, []string{"lean-both"}},
		{[]string{"P0171", "P0174", "P0300", "P0302"}, []string{"lean-both", "lean-misfire"}},
		{[]string{"P0172", "P0175"}, []string{"rich-both"}},
		{[]string{"P0301", "P0304"}, []string{"misfire-pair"}},
		{[]string{"P0301", "P0304", "P0306"}, nil}, // six cylinders: no fixed pairs
		{[]string{"P0107", "P0122", "P0532"}, []string{"ref5v"}},
		{[]string{"P0642", "P0122"}, []string{"ref5v"}},
		{[]string{"P0107"}, nil},
		{[]string{"U0100", "U0121", "U0155"}, []string{"network"}},
		{[]string{"U0100"}, nil},
		{[]string{"P0562", "P0335", "U0121"}, []string{"voltage"}},
		{[]string{"P0562"}, nil},
		{[]string{"P0420", "P0134"}, []string{"cat-o2"}},
		{[]string{"P0420", "P0303"}, []string{"cat-misfire"}},
		{[]string{"P0016", "P0011"}, []string{"timing"}},
		{[]string{"P0335", "P0340"}, []string{"timing"}},
		{[]string{"P0299", "P0101"}, []string{"boost-leak"}},
		{[]string{"C0031", "C0037"}, []string{"wheel-speed"}},
		{[]string{"P0455", "P0456"}, []string{"evap-cap"}},
		{[]string{"p0171-00", " P0174 "}, []string{"lean-both"}}, // case and failure type
		{nil, nil},
	}
	for _, c := range cases {
		var got []string
		for _, f := range Correlate(c.codes) {
			got = append(got, f.ID)
			if f.Title.Get("ru") == "" || f.Text.Get("en") == "" || len(f.Codes) == 0 {
				t.Errorf("%v: finding %s is incomplete", c.codes, f.ID)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%v: %v, want %v", c.codes, got, c.want)
		}
	}
	f := Correlate([]string{"P0174", "P0171", "P0171"})
	if len(f) != 1 || strings.Join(f[0].Codes, ",") != "P0171,P0174" {
		t.Errorf("codes of the finding: %+v", f)
	}
}

// Every rule has both languages and a title.
func TestRulesText(t *testing.T) {
	ids := map[string]bool{}
	for _, r := range rules {
		if ids[r.id] {
			t.Errorf("rule %s twice", r.id)
		}
		ids[r.id] = true
		if r.title.Get("en") == "" || r.title.Get("ru") == r.title.Get("en") || r.text.Get("ru") == "" {
			t.Errorf("rule %s: missing text", r.id)
		}
		for _, c := range r.checks {
			if c["en"] == "" || c["ru"] == "" {
				t.Errorf("rule %s: a check without both languages", r.id)
			}
		}
	}
}
