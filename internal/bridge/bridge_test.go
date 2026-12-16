package bridge

import (
	"context"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/elm327"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/obd"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vehicle"
)

// A Микас-7.1 on the legacy K-Line protocol, seen through the bridge by
// the ELM327 driver as if it were an OBD-II car.
func TestBridgeSynthesisedOBD(t *testing.T) {
	ctx := context.Background()
	sess, err := vehicle.Connect(ctx, vehicle.Config{Adapter: vehicle.AdapterSim, Profile: vehicle.ProfileRuLegacy, SimVariant: "gaz-mikas"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	srv, err := Start("127.0.0.1:0", func() *vehicle.Session { return sess }, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	port, err := elm327.DialTCP(srv.Addr(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := elm327.Open(ctx, port, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	ch, err := dev.Open(ctx, elm327.Spec{Proto: '0'})
	if err != nil {
		t.Fatal(err)
	}
	h, err := obd.NewHandler(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	vals, err := h.Read(ctx, []string{"obd.0C", "obd.05", "obd.42"})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vals {
		if !v.OK {
			t.Fatalf("%s not available through the bridge: %+v", v.ID, vals)
		}
	}
	if vals[0].V < 500 || vals[2].V < 10 {
		t.Fatalf("implausible values %+v", vals)
	}
}

// An OBD-II car is passed through unchanged.
func TestBridgePassThrough(t *testing.T) {
	ctx := context.Background()
	sess, err := vehicle.Connect(ctx, vehicle.Config{Adapter: vehicle.AdapterSim, Profile: vehicle.ProfileOBD, SimVariant: "can"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	srv, err := Start("127.0.0.1:0", func() *vehicle.Session { return sess }, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	port, err := elm327.DialTCP(srv.Addr(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := elm327.Open(ctx, port, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	ch, err := dev.Open(ctx, elm327.Spec{Proto: '0'})
	if err != nil {
		t.Fatal(err)
	}
	h, err := obd.NewHandler(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	codes, err := h.ReadDTC(ctx)
	if err != nil || len(codes) != 2 {
		t.Fatalf("%v %v", codes, err)
	}
}

// A read-only bridge refuses writing, unlocking, restarting and
// programming, and passes everything that reads.
func TestRefused(t *testing.T) {
	refused := [][]byte{{0x2E, 0xF1, 0x90}, {0x27, 0x01}, {0x11, 0x01}, {0x31, 0x01, 0xFF, 0x00},
		{0x34, 0x00}, {0x10, 0x02}, {0x10, 0x82}, {0x10, 0x85}, {0x2F, 0x00, 0x01, 0x03}, {0x3B, 0x01}, {0x85, 0x02}}
	allowed := [][]byte{{0x01, 0x0C}, {0x03}, {0x04}, {0x09, 0x02}, {0x22, 0xF1, 0x90}, {0x19, 0x02, 0xFF},
		{0x10, 0x01}, {0x10, 0x03}, {0x10, 0x81}, {0x21, 0x01}, {0x1A, 0x80}, {0x18, 0x00, 0xFF, 0x00}, {0x14, 0xFF, 0xFF, 0xFF}, {0x3E, 0x00}}
	for _, r := range refused {
		if !Refused(r) {
			t.Errorf("% X passed", r)
		}
	}
	for _, r := range allowed {
		if Refused(r) {
			t.Errorf("% X refused", r)
		}
	}
}

func TestFunctionalHeader(t *testing.T) {
	for _, h := range [][]byte{{0x07, 0xDF}, {0x68, 0x6A, 0xF1}, {0xC1, 0x33, 0xF1}, {0xDB, 0x33, 0xF1}, {0x18, 0xDB, 0x33, 0xF1}} {
		if !functionalHeader(h) {
			t.Errorf("% X not taken as functional", h)
		}
	}
	for _, h := range [][]byte{nil, {0x07, 0xE0}, {0x81, 0x10, 0xF1}, {0xDA, 0x10, 0xF1}, {0x18, 0xDA, 0x10, 0xF1}} {
		if functionalHeader(h) {
			t.Errorf("% X taken as functional", h)
		}
	}
}

// The ELM327 driver, through the bridge's ELM327 emulator, reaches a
// VAZ Январь-7.2 (KWP2000 without OBD-II) with the automatic profiles.
func TestELMRussianAuto(t *testing.T) {
	ctx := context.Background()
	car, err := vehicle.Connect(ctx, vehicle.Config{Adapter: vehicle.AdapterSim, Profile: vehicle.ProfileRuKWP, SimVariant: "vaz-j72"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer car.Close()
	srv, err := Start("127.0.0.1:0", func() *vehicle.Session { return car }, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	for _, profile := range []string{vehicle.ProfileRuAuto, vehicle.ProfileRuKWP} {
		sess, err := vehicle.Connect(ctx, vehicle.Config{Adapter: vehicle.AdapterELMWiFi, Port: srv.Addr(), Profile: profile}, nil, nil)
		if err != nil {
			t.Fatalf("%s: %v", profile, err)
		}
		e, err := sess.ECU("")
		if err != nil {
			sess.Close()
			t.Fatal(err)
		}
		d := e.Handler().Describe()
		sess.Close()
		if d.Definition != "vaz-j72" || d.Family != "ru-kwp" {
			t.Errorf("%s: definition %q family %q, want vaz-j72 / ru-kwp", profile, d.Definition, d.Family)
		}
	}
}
