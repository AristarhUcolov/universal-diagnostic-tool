package kline

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/serial"
)

// cablePort is a KKL cable: every byte written comes back as the echo
// while the cable has its +12 V from the car.
type cablePort struct {
	powered bool
	in      []byte
}

func (p *cablePort) Read(b []byte) (int, error) {
	if len(p.in) == 0 {
		return 0, serial.ErrTimeout
	}
	n := copy(b, p.in)
	p.in = p.in[n:]
	return n, nil
}

func (p *cablePort) Write(b []byte) (int, error) {
	if p.powered {
		p.in = append(p.in, b...)
	}
	return len(b), nil
}

func (p *cablePort) Close() error                       { return nil }
func (p *cablePort) SetReadTimeout(time.Duration) error { return nil }
func (p *cablePort) SetBaud(int) error                  { return nil }
func (p *cablePort) SetBreak(bool) error                { return nil }
func (p *cablePort) SetDTR(bool) error                  { return nil }
func (p *cablePort) SetRTS(bool) error                  { return nil }
func (p *cablePort) Flush() error                       { p.in = nil; return nil }
func (p *cablePort) Name() string                       { return "test" }

func TestEcho(t *testing.T) {
	port := &cablePort{powered: true}
	l := &SerialLine{port: port, baud: 9600, echo: EchoAuto, log: journal.Discard}
	if err := l.Send([]byte{0x02, 0xFE, 0x0D}, 0); err != nil || l.echo != EchoOn {
		t.Fatalf("powered cable: %v, echo mode %v", err, l.echo)
	}

	// The supply goes away in the middle of a session (seen on a real
	// GAZ-3110 while clearing codes): nothing comes back at all.
	port.powered = false
	if err := l.Send([]byte{0x62, 0x0E, 0x08, 0x88, 0x0D}, 0); !errors.Is(err, ErrNoEcho) {
		t.Fatalf("cable without power: %v", err)
	}

	// Another byte on the bus is a collision, not a lost supply.
	port.powered = true
	port.in = []byte{0x55}
	if err := l.Send([]byte{0x01, 0xFF, 0x0D}, 0); !errors.Is(err, ErrEcho) {
		t.Fatalf("collision: %v", err)
	}
}

// baudPort records the speeds it is set to; speeds below min are refused.
type baudPort struct {
	cablePort
	bauds []int
	min   int
}

func (p *baudPort) SetBaud(b int) error {
	if b < p.min {
		return errors.New("speed not supported")
	}
	p.bauds = append(p.bauds, b)
	return nil
}

// TestWakeUpBaud: without a break signal the low pulse is a zero byte at
// a low speed: 360 baud for the 25 ms of a KWP2000 fast init, 129 baud for
// the 70 ms of a Honda motorcycle.
func TestWakeUpBaud(t *testing.T) {
	for _, c := range []struct {
		low  time.Duration
		want int
	}{{25 * time.Millisecond, 360}, {70 * time.Millisecond, 129}} {
		port := &baudPort{}
		l := &SerialLine{port: port, baud: 10400, opt: Options{Init: InitBaud360}, log: journal.Discard}
		if err := l.WakeUp(c.low, time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if len(port.bauds) != 2 || port.bauds[0] != c.want || port.bauds[1] != 10400 {
			t.Errorf("%v low: speeds %v, want %d, then 10400", c.low, port.bauds, c.want)
		}
	}
	// An adapter that cannot go that slow (FTDI stops at 183 baud) says so.
	port := &baudPort{min: 183}
	l := &SerialLine{port: port, baud: 10400, opt: Options{Init: InitBaud360}, log: journal.Discard}
	if err := l.WakeUp(70*time.Millisecond, time.Millisecond); err == nil || !strings.Contains(err.Error(), "129 baud") {
		t.Errorf("slow speed refused: %v", err)
	}
}
