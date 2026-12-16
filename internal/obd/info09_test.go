package obd

import (
	"context"
	"testing"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
)

func TestParsePerformance(t *testing.T) {
	// 640 conditions, 812 ignitions, catalyst 1: 120/450, catalyst 2: 0/0.
	p, ok := ParsePerformance(0x08, hexutil.MustParse("02 80 03 2C 00 78 01 C2 00 00 00 00"))
	if !ok || p.Diesel || p.Conditions != 640 || p.Ignitions != 812 || len(p.Ratios) != 2 {
		t.Fatalf("%+v %v", p, ok)
	}
	if r := p.Ratios[0]; r.ID != "cat1" || r.Completed != 120 || r.Conditions != 450 || r.Value() < 0.266 || r.Value() > 0.267 {
		t.Errorf("catalyst 1: %+v", r)
	}
	if p.Ratios[1].Value() != 0 {
		t.Errorf("a monitor without conditions has ratio %v", p.Ratios[1].Value())
	}
	d, ok := ParsePerformance(0x0B, hexutil.MustParse("00 10 00 20 00 05 00 0A"))
	if !ok || !d.Diesel || len(d.Ratios) != 1 || d.Ratios[0].ID != "hccat" {
		t.Errorf("diesel: %+v", d)
	}
	if _, ok := ParsePerformance(0x08, []byte{1, 2}); ok {
		t.Error("two bytes accepted")
	}
}

// K-Line answers to 09 00 carry a message count before the mask.
func TestInfoSupportedKLine(t *testing.T) {
	ch := &fakeChan{answer: func(req []byte) []diag.Message {
		if hexutil.Format(req) == "09 00" {
			return []diag.Message{msg(0x10, "49 00 01 55 40 00 00")}
		}
		return nil
	}}
	c := NewClient(ch)
	c.CAN = false
	sup, err := c.InfoSupported(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range []byte{0x02, 0x04, 0x06, 0x08, 0x0A} {
		if !sup[0x10][info] {
			t.Errorf("info type %02X not seen", info)
		}
	}
	if sup[0x10][0x01] || sup[0x10][0x0B] {
		t.Errorf("wrong bits: %v", sup[0x10])
	}
}
