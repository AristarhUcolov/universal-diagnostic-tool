//go:build windows

package rp1210

import (
	"context"
	"encoding/binary"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j1587"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j1939"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
)

// driver is a client of an RP1210 DLL. All its calls run on one locked
// OS thread: several drivers need that.
type driver struct {
	dll    *windows.LazyDLL
	procs  map[string]*windows.LazyProc
	client int16
	name   string
	log    journal.Logger
	ch     chan func()
	quit   chan struct{}
	once   sync.Once
}

// do runs f on the driver's thread; after Close it does nothing and
// returns false (a late request gets an error, not a crash).
func (d *driver) do(f func()) bool {
	done := make(chan struct{})
	select {
	case d.ch <- func() { f(); close(done) }:
	case <-d.quit:
		return false
	}
	<-done
	return true
}

func (d *driver) stop() { d.once.Do(func() { close(d.quit) }) }

// openDriver loads the adapter's DLL and starts its thread.
func openDriver(a Adapter, log journal.Logger) (*driver, error) {
	d := &driver{dll: windows.NewLazyDLL(a.Implementation + ".dll"), procs: map[string]*windows.LazyProc{},
		name: fmt.Sprintf("RP1210 %s (%s)", a.Description, a.Implementation), log: journal.Or(log),
		ch: make(chan func()), quit: make(chan struct{})}
	if err := d.dll.Load(); err != nil {
		return nil, fmt.Errorf("rp1210: cannot load %s.dll (32-bit drivers need the 32-bit build of this program): %w", a.Implementation, err)
	}
	for _, n := range []string{"RP1210_ClientConnect", "RP1210_ClientDisconnect", "RP1210_SendMessage", "RP1210_ReadMessage", "RP1210_SendCommand", "RP1210_GetErrorMsg"} {
		p := d.dll.NewProc(n)
		if err := p.Find(); err != nil {
			return nil, fmt.Errorf("rp1210: %s.dll lacks %s", a.Implementation, n)
		}
		d.procs[n] = p
	}
	go func() {
		runtime.LockOSThread()
		for {
			select {
			case f := <-d.ch:
				f()
			case <-d.quit:
				return
			}
		}
	}()
	return d, nil
}

// connect opens a client with the first protocol string the driver
// accepts and lets all messages through the filters.
func (d *driver) connect(a Adapter, protocols ...string) error {
	var client int16 = -1
	for _, name := range protocols {
		proto := []byte(name + "\x00")
		var r uintptr
		d.do(func() {
			r, _, _ = d.procs["RP1210_ClientConnect"].Call(0, uintptr(a.DeviceID), uintptr(unsafe.Pointer(&proto[0])), 0, 0, 0)
		})
		runtime.KeepAlive(proto)
		client = int16(uint16(r))
		if client >= 0 && client <= 127 {
			break
		}
		journal.Warnf(d.log, "rp1210", "ClientConnect with %q failed: %s", name, d.errorText(client))
	}
	if client < 0 || client > 127 {
		err := fmt.Errorf("rp1210: ClientConnect failed: %s", d.errorText(client))
		d.stop()
		return err
	}
	d.client = client
	d.command(cmdSetAllFiltersPass, nil)
	return nil
}

// Link is a J1939 connection through an RP1210 adapter; it implements
// j1939.Link. The adapter's driver does the transport protocol.
type Link struct {
	*driver
	addr byte
}

// OpenJ1939 connects to the adapter's J1939 protocol and claims addr.
func OpenJ1939(a Adapter, addr byte, log journal.Logger) (j1939.Link, error) {
	d, err := openDriver(a, log)
	if err != nil {
		return nil, err
	}
	// "Baud=Auto" is RP1210C; older drivers only know plain "J1939".
	if err := d.connect(a, "J1939:Baud=Auto", "J1939"); err != nil {
		return nil, err
	}
	l := &Link{driver: d, addr: addr}
	// Claim our address: address, NAME (8 bytes), block until done.
	claim := make([]byte, 10)
	claim[0] = addr
	binary.LittleEndian.PutUint64(claim[1:], j1939.ToolName)
	claim[9] = 0
	if st := l.command(cmdProtectJ1939Addr, claim); st != 0 {
		journal.Warnf(l.log, "rp1210", "address claim returned %s", l.errorText(st))
	}
	journal.Infof(l.log, "rp1210", "%s connected as J1939 client %d", l.name, d.client)
	return l, nil
}

func (d *driver) command(cmd int, data []byte) int16 {
	var r uintptr
	var p uintptr
	if len(data) > 0 {
		p = uintptr(unsafe.Pointer(&data[0]))
	}
	d.do(func() {
		r, _, _ = d.procs["RP1210_SendCommand"].Call(uintptr(cmd), uintptr(d.client), p, uintptr(len(data)))
	})
	runtime.KeepAlive(data)
	return int16(uint16(r))
}

func (d *driver) errorText(code int16) string {
	buf := make([]byte, 81)
	d.do(func() {
		d.procs["RP1210_GetErrorMsg"].Call(uintptr(code), uintptr(unsafe.Pointer(&buf[0])))
	})
	s := string(buf)
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		s = fmt.Sprintf("error %d", code)
	}
	return s
}

// Name names the adapter.
func (d *driver) Name() string { return d.name }

// send hands a message in the driver's format to RP1210_SendMessage
// (blocking until it is on the bus).
func (d *driver) send(buf []byte) error {
	var r uintptr
	if !d.do(func() {
		r, _, _ = d.procs["RP1210_SendMessage"].Call(uintptr(d.client), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 1)
	}) {
		return errClosed
	}
	runtime.KeepAlive(buf)
	if st := int16(uint16(r)); st != 0 {
		return fmt.Errorf("rp1210: send failed: %s", d.errorText(st))
	}
	return nil
}

// read polls RP1210_ReadMessage until a message longer than min bytes
// comes or the timeout passes.
func (d *driver) read(ctx context.Context, timeout time.Duration, min int) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 1800)
	for {
		var r uintptr
		if !d.do(func() {
			r, _, _ = d.procs["RP1210_ReadMessage"].Call(uintptr(d.client), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		}) {
			return nil, errClosed
		}
		n := int16(uint16(r))
		if int(n) > min {
			return append([]byte(nil), buf[:n]...), nil
		}
		if n < 0 {
			return nil, fmt.Errorf("rp1210: read failed: %s", d.errorText(n))
		}
		if time.Now().After(deadline) {
			return nil, errTimeout
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (d *driver) close() {
	d.do(func() { d.procs["RP1210_ClientDisconnect"].Call(uintptr(d.client)) })
	d.stop()
}

// Address implements j1939.Link.
func (l *Link) Address() byte { return l.addr }

// Send implements j1939.Link.
func (l *Link) Send(ctx context.Context, m j1939.Message) error {
	if m.Priority == 0 {
		m.Priority = 6
	}
	buf := []byte{byte(m.PGN), byte(m.PGN >> 8), byte(m.PGN >> 16), m.Priority & 7, l.addr, m.Dst}
	err := l.send(append(buf, m.Data...))
	if err == errClosed {
		return j1939.ErrClosed
	}
	return err
}

// Recv implements j1939.Link (polls the adapter without blocking).
func (l *Link) Recv(ctx context.Context, timeout time.Duration) (j1939.Message, error) {
	// timestamp(4) PGN(3) priority(1) source(1) destination(1) data
	b, err := l.read(ctx, timeout, 10)
	switch err {
	case nil:
	case errClosed:
		return j1939.Message{}, j1939.ErrClosed
	case errTimeout:
		return j1939.Message{}, j1939.ErrTimeout
	default:
		return j1939.Message{}, err
	}
	return j1939.Message{PGN: uint32(b[4]) | uint32(b[5])<<8 | uint32(b[6])<<16, Priority: b[7] & 7,
		Src: b[8], Dst: b[9], Data: b[10:], Time: time.Now()}, nil
}

// Request asks for a PGN (used by the J1939 handler).
func (l *Link) Request(ctx context.Context, pgn uint32, dst byte) error {
	return l.Send(ctx, j1939.Message{PGN: j1939.PGNRequest, Priority: 6, Dst: dst, Data: []byte{byte(pgn), byte(pgn >> 8), byte(pgn >> 16)}})
}

// Close implements j1939.Link.
func (l *Link) Close() error {
	l.close()
	return nil
}

// J1708Link is a J1708/J1587 connection through an RP1210 adapter; it
// implements j1587.Link. In the driver's default ("converted") mode the
// adapter adds the checksum when sending and checks and removes it when
// receiving.
type J1708Link struct {
	*driver
}

// OpenJ1708 connects to the adapter's J1708 protocol.
func OpenJ1708(a Adapter, log journal.Logger) (j1587.Link, error) {
	d, err := openDriver(a, log)
	if err != nil {
		return nil, err
	}
	if err := d.connect(a, "J1708", "J1708:Baud=9600"); err != nil {
		return nil, err
	}
	journal.Infof(d.log, "rp1210", "%s connected as J1708 client %d", d.name, d.client)
	return &J1708Link{driver: d}, nil
}

// Send implements j1587.Link: priority, MID, data.
func (l *J1708Link) Send(ctx context.Context, m j1587.Message) error {
	prio := m.Priority
	if prio < 1 || prio > 8 {
		prio = j1587.PriorityDiagnosis
	}
	err := l.send(append([]byte{prio, m.MID}, m.Data...))
	if err == errClosed {
		return j1587.ErrClosed
	}
	return err
}

// Recv implements j1587.Link: timestamp(4), MID, data.
func (l *J1708Link) Recv(ctx context.Context, timeout time.Duration) (j1587.Message, error) {
	b, err := l.read(ctx, timeout, 4)
	switch err {
	case nil:
	case errClosed:
		return j1587.Message{}, j1587.ErrClosed
	case errTimeout:
		return j1587.Message{}, j1587.ErrTimeout
	default:
		return j1587.Message{}, err
	}
	return j1587.Message{MID: b[4], Data: b[5:], Time: time.Now()}, nil
}

// Close implements j1587.Link.
func (l *J1708Link) Close() error {
	l.close()
	return nil
}
