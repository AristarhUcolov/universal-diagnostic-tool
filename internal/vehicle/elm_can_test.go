package vehicle

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/elm327"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/sim"
)

// elmTruck serves an emulated Wi-Fi ELM327 plugged into the simulated
// J1939 truck and returns its address.
func elmTruck(t *testing.T) string {
	t.Helper()
	bus := sim.NewCANBus(250000)
	e := sim.NewEngine()
	bus.AttachJ1939Engine(e)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ln.Close()
		bus.Close()
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = elm327.NewEmulator(sim.NewELMBackend(bus, e)).Serve(context.Background(), c)
			}()
		}
	}()
	return ln.Addr().String()
}

// A truck through a cheap ELM327: J1939 listens with AT MA, requests go
// through the adapter.
func TestELMJ1939(t *testing.T) {
	t.Parallel()
	addr := elmTruck(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	s, err := Connect(ctx, Config{Adapter: AdapterELMWiFi, Port: addr, Profile: ProfileJ1939}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e, err := s.ECU("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.Desc.Notes.Get("en"), "ELM327") || s.Bus() == nil || s.canBitrate != 250000 {
		t.Fatalf("description %+v, bus %v, %d bit/s", e.Desc, s.Bus() != nil, s.canBitrate)
	}
	if v, err := s.Voltage(ctx); err != nil || v < 11 {
		t.Fatalf("voltage %v %v", v, err)
	}
	codes, err := e.Handler().ReadDTC(ctx)
	if err != nil || len(codes) != 4 {
		t.Fatalf("codes %v %v", codes, err)
	}
	if _, err := s.Scan(ctx, nil); !errors.Is(err, ErrScanJ1939) {
		t.Fatalf("scan: %v", err)
	}
}

// The bus monitor on an ELM327 finds the bit rate by listening.
func TestELMMonitor(t *testing.T) {
	t.Parallel()
	addr := elmTruck(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := Connect(ctx, Config{Adapter: AdapterELMWiFi, Port: addr, Profile: ProfileMonitor}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Bus() == nil || s.canBitrate != 250000 || len(s.ECUs()) != 0 {
		t.Fatalf("bus %v at %d, units %d", s.Bus() != nil, s.canBitrate, len(s.ECUs()))
	}
	_, events := s.Subscribe()
	if err := s.StartMonitor(); err != nil {
		t.Fatal(err)
	}
	defer s.StopMonitor()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Type != "can" {
				continue
			}
			list, _ := ev.Data.([]MonitorEntry)
			for _, m := range list {
				if m.PGN == 61444 {
					if err := s.SendFrame(ctx, "7DF#0201000000000000"); err == nil || !strings.Contains(err.Error(), "only listens") {
						t.Fatalf("send through a listening ELM327: %v", err)
					}
					return
				}
			}
		case <-timeout:
			t.Fatal("no EEC1 in the monitor")
		}
	}
}
