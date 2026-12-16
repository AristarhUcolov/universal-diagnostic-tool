package honda

import (
	"bytes"
	"errors"
	"testing"
)

// The frames below are the ones enthusiasts logged on real motorcycles.
func TestEncode(t *testing.T) {
	cases := []struct {
		typ     byte
		payload []byte
		want    []byte
	}{
		{TypeWake, []byte{0x72}, []byte{0xFE, 0x04, 0x72, 0x8C}},
		{TypeWakeAck, []byte{0x72}, []byte{0x0E, 0x04, 0x72, 0x7C}},
		{TypeRequest, []byte{0x00, 0xF0}, []byte{0x72, 0x05, 0x00, 0xF0, 0x99}},
		{TypeResponse, []byte{0x00}, []byte{0x02, 0x04, 0x00, 0xFA}},
	}
	for _, c := range cases {
		got := Encode(c.typ, c.payload)
		if !bytes.Equal(got, c.want) {
			t.Errorf("Encode(%02X, % X) = % X, want % X", c.typ, c.payload, got, c.want)
		}
		typ, payload, err := Decode(got)
		if err != nil || typ != c.typ || !bytes.Equal(payload, c.payload) {
			t.Errorf("Decode(% X) = %02X % X %v", got, typ, payload, err)
		}
	}
}

func TestDecodeErrors(t *testing.T) {
	if _, _, err := Decode([]byte{0x02, 0x04, 0x00, 0xFB}); !errors.Is(err, ErrChecksum) {
		t.Errorf("bad checksum: %v", err)
	}
	for _, f := range [][]byte{nil, {0x02, 0x04}, {0x02, 0x05, 0x00, 0xF9}, {0x02, 0x02, 0xFC}} {
		if _, _, err := Decode(f); err == nil {
			t.Errorf("Decode(% X) accepted", f)
		}
	}
}

func TestRefused(t *testing.T) {
	refused := [][]byte{
		{0x27, 0x0B},             // security access
		{0x7D, 0x01},             // erase
		{0x7E, 0x01, 0x02},       // write
		{0x82, 0x82, 0x00},       // read the flash memory
		{0x00, 0xF1},             // write mode
		{0x00, 0x01, 0x02, 0x03}, // anything else of group 00
	}
	for _, p := range refused {
		if !Refused(p) {
			t.Errorf("% X not refused", p)
		}
	}
	allowed := [][]byte{{0x00, 0xF0}, {0x71, 0x11}, {0x74, 0x01}, {0x73, 0x02}, {0x60, 0x03}, {0x00}}
	for _, p := range allowed {
		if Refused(p) {
			t.Errorf("% X refused", p)
		}
	}
	l := &Link{}
	if _, err := l.Request(t.Context(), []byte{0x27, 0x01}); !errors.Is(err, ErrRefused) {
		t.Errorf("Request(27 01): %v", err)
	}
}

func TestParseCodes(t *testing.T) {
	codes, more := ParseCodes([]byte{0x74, 0x01, 0x02, 0x07, 0x02, 0x36, 0x01, 0x00, 0x00})
	if !more || len(codes) != 2 || codes[0].String() != "7-2" || codes[1].String() != "54-1" {
		t.Fatalf("codes %v more %v", codes, more)
	}
	if codes, more := ParseCodes([]byte{0x73, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}); more || len(codes) != 0 {
		t.Fatalf("empty page: %v %v", codes, more)
	}
	if codes, more := ParseCodes([]byte{0x74}); more || codes != nil {
		t.Fatalf("short page: %v %v", codes, more)
	}
}

func TestLiveDecode(t *testing.T) {
	// 1500 rpm, throttle 0.5 V / 0 %, coolant 2.0 V / 85 °C, intake
	// 3.1 V / 25 °C, MAP 1.5 V / 35 kPa, FF FF, 13.8 V, 0 km/h,
	// injection 0x0271.
	data := []byte{0x05, 0xDC, 0x1A, 0x00, 0x66, 0x7D, 0x9E, 0x41, 0x4D, 0x23, 0xFF, 0xFF, 0x8A, 0x00, 0x02, 0x71}
	want := map[string]float64{
		"honda.rpm": 1500, "honda.tps": 0, "honda.ect": 85, "honda.iat": 25,
		"honda.map": 35, "honda.battery": 13.8, "honda.speed": 0, "honda.inj": 0x271,
	}
	for i := range LiveParams {
		p := &LiveParams[i]
		v, ok := p.Decode(data)
		if !ok {
			t.Errorf("%s not decoded", p.ID)
			continue
		}
		if w, check := want[p.ID]; check && (v < w-0.01 || v > w+0.01) {
			t.Errorf("%s = %v, want %v", p.ID, v, w)
		}
	}
	if v, ok := LiveParams[1].Decode(data); !ok || v < 0.5 || v > 0.52 {
		t.Errorf("TPS voltage %v", v)
	}
	if _, ok := LiveParams[0].Decode(data[:1]); ok {
		t.Error("value decoded from a short table")
	}
}

func TestSwitchText(t *testing.T) {
	for _, b := range []byte{0, 1, 3} {
		if txt, ok := switchText(b); !ok || txt.Get("en") == "" || txt.Get("ru") == "" {
			t.Errorf("switch %d: %v %v", b, txt, ok)
		}
	}
	if _, ok := switchText(2); ok {
		t.Error("unknown switch state named")
	}
}
