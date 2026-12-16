package ecu

import (
	"context"
	"testing"
)

// A KWP2000 unit at an address other than the engine's (ABS at 0x28,
// airbag at 0x58) must never get the engine description: it carries
// output tests for injectors and the fuel pump.
func TestMatchKWPKeepsAddress(t *testing.T) {
	lib := Builtin()
	ctx := context.Background()
	for _, addr := range []int{0x28, 0x58, 0x11} {
		ch := &echoChannel{resp: make(chan []byte, 4)}
		if d := lib.MatchKWP(ctx, ch, "kwp2000", "", addr, nil); d != nil {
			t.Errorf("unit at 0x%02X got description %q", addr, d.ID)
		}
	}
	// At the engine address the fallback applies with its own profile,
	// not with the "any KWP2000 unit" profile.
	ch := &echoChannel{resp: make(chan []byte, 4)}
	if d := lib.MatchKWP(ctx, ch, "kwp2000", "ru-kwp", 0x10, nil); d == nil || d.ID != "ru-kwp-generic" {
		t.Errorf("engine at 0x10 got %v, want ru-kwp-generic", d)
	}
	ch = &echoChannel{resp: make(chan []byte, 4)}
	if d := lib.MatchKWP(ctx, ch, "kwp2000", "", 0x10, nil); d != nil {
		t.Errorf("unidentified unit at 0x10 with the generic profile got %q", d.ID)
	}
	// Motorcycles: the profile and the address select the description.
	for addr, want := range map[int]string{0x12: "suzuki-sds", 0x11: "kawasaki-kds"} {
		ch = &echoChannel{resp: make(chan []byte, 4)}
		if d := lib.MatchKWP(ctx, ch, "kwp2000", "moto", addr, nil); d == nil || d.ID != want {
			t.Errorf("motorcycle unit at 0x%02X got %v, want %s", addr, d, want)
		}
	}
}
