package elm327

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/can"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/serial"
)

// BusConfig chooses how an ELM327 listens to a CAN bus.
type BusConfig struct {
	// Bitrate is 500000 or 250000; other rates need AT PB (ELM327 v1.4
	// and later). Zero means 250 kbit/s for J1939, 500 kbit/s otherwise.
	Bitrate int
	// J1939 uses the adapter's own SAE J1939 support for requests.
	J1939 bool
}

// ErrListenOnly is returned for a frame the adapter cannot send: an
// ELM327 that monitors the bus sends nothing but J1939 requests.
var ErrListenOnly = errors.New("elm327: the adapter only listens to the bus here; it cannot send this frame")

// Bus is an ELM327 used as a CAN bus. It listens with AT MA, a silent
// monitor (no acknowledgements, no error frames), and turns the printed
// lines into frames. In J1939 mode the adapter also sends requests
// (PGN 59904) itself and negotiates the multi-packet answers to them
// (J1939-21 RTS/CTS), which a monitor alone could not do.
//
// A cheap adapter prints far fewer frames than a busy bus carries: at
// 38400 baud about 150 a second. It then reports BUFFER FULL and the
// monitor starts again; the frames in between are lost, so values
// arrive less often, but they arrive.
type Bus struct {
	dev    *Device
	log    journal.Logger
	cfg    BusConfig
	native bool // J1939 requests through the adapter
	proto  string
	name   string

	frames chan can.Frame
	cmds   chan busCmd
	quit   chan struct{}
	done   chan struct{}
	once   sync.Once

	dst byte // destination in the request header now set (worker only)

	voltMu sync.Mutex
	volt   float64
	voltAt time.Time

	heard, junk, full, dropped atomic.Int64
	warned                     map[string]bool // worker only
	monErr                     error           // the monitor cannot run (worker only)
}

type busCmd struct {
	ctx  context.Context
	run  func() error
	done chan error
}

// OpenBus sets the adapter up to listen to a CAN bus and starts the
// monitor. Frames come from Recv. Close stops the monitor; the device
// stays open. While the bus is open every other use of the device has
// to go through it (Voltage).
func (d *Device) OpenBus(ctx context.Context, cfg BusConfig) (*Bus, error) {
	if cfg.Bitrate == 0 {
		cfg.Bitrate = 500000
		if cfg.J1939 {
			cfg.Bitrate = 250000
		}
	}
	b := &Bus{dev: d, log: d.log, cfg: cfg, name: d.Name(), dst: 0xFF, warned: map[string]bool{},
		frames: make(chan can.Frame, 4096), cmds: make(chan busCmd, 16),
		quit: make(chan struct{}), done: make(chan struct{})}
	if err := b.setup(ctx); err != nil {
		return nil, err
	}
	go b.run()
	return b, nil
}

// pbDivisor returns the AT PB divisor for a bit rate (500 kbit/s divided
// by it), or 0 when the adapter cannot make that rate.
func pbDivisor(bitrate int) int {
	if bitrate <= 0 {
		return 0
	}
	div := int(math.Round(500000 / float64(bitrate)))
	if div < 1 || div > 64 {
		return 0
	}
	if got := 500000 / float64(div); math.Abs(got-float64(bitrate)) > float64(bitrate)/100 {
		return 0
	}
	return div
}

func (b *Bus) setup(ctx context.Context) error {
	d := b.dev
	for _, c := range []string{"ATD", "ATE0", "ATL0", "ATH1"} {
		if _, err := d.Cmd(ctx, c, 2*time.Second); err != nil {
			return fmt.Errorf("elm327: %s: %w", c, err)
		}
	}
	// Settings old firmware and clones may not know.
	optional := func(c string) bool {
		_, err := d.Cmd(ctx, c, 2*time.Second)
		return err == nil
	}
	optional("ATD0")   // no data length column
	optional("ATCSM1") // silent monitoring: no acknowledgements while listening
	br := b.cfg.Bitrate
	div := pbDivisor(br)
	switch {
	case b.cfg.J1939 && br == 250000 && optional("ATSPA"):
		b.proto, b.native = "A", true
	case b.cfg.J1939 && div > 0 && optional(fmt.Sprintf("ATPB42%02X", div)) && optional("ATSPB"):
		// Protocol B with J1939 formatting (AT PB 42 01 is 500 kbit/s).
		b.proto, b.native = "B", true
	case !b.cfg.J1939 && div > 0 && optional(fmt.Sprintf("ATPBE0%02X", div)) && optional("ATSPB"):
		// Protocol B: no formatting, any data length, 11- and 29-bit
		// identifiers both received.
		b.proto = "B"
	}
	if b.proto == "" {
		// Firmware without J1939 or AT PB: the ISO 15765 protocols listen
		// at 500 and 250 kbit/s. J1939 then only listens.
		fallback := map[bool]map[int]string{
			true:  {250000: "9", 500000: "7"},
			false: {500000: "6", 250000: "8"},
		}[b.cfg.J1939][br]
		if fallback == "" || !optional("ATSP"+fallback) {
			return fmt.Errorf("elm327: the adapter cannot listen at %d kbit/s (it does not know AT PB)", br/1000)
		}
		b.proto = fallback
		if b.cfg.J1939 {
			journal.Warnf(b.log, "elm", "the adapter does not know the J1939 protocol (AT SP A): it can only listen; identification, stored codes and clearing need requests")
		}
	}
	compact := true
	if b.native {
		// J1939 formatting stays on, for the requests; the identifiers
		// are printed as four raw bytes (AT JHF0). Without JHF0 the
		// priority-PGN-source form is read by its spaces.
		compact = optional("ATJHF0")
		// Answers to a global request come from several units: wait a
		// fixed time after the last one (200 ms, times 5 for J1939).
		optional("ATAT0")
		optional("ATST32")
		optional("ATJTM5")
	} else if _, err := d.Cmd(ctx, "ATCAF0", 2*time.Second); err != nil {
		return fmt.Errorf("elm327: ATCAF0: %w", err)
	}
	spaces := "ATS0" // fewer characters: more frames per second
	if !compact {
		spaces = "ATS1"
	}
	if _, err := d.Cmd(ctx, spaces, 2*time.Second); err != nil {
		return fmt.Errorf("elm327: %s: %w", spaces, err)
	}
	mode := "listening only"
	if b.native {
		mode = "J1939 requests through the adapter"
	}
	journal.Infof(b.log, "elm", "CAN bus at %d kbit/s, protocol %s (%s)", br/1000, b.proto, mode)
	return nil
}

// Requests reports whether J1939 requests can be sent.
func (b *Bus) Requests() bool { return b.native }

// Protocol returns the ELM327 protocol the bus listens with.
func (b *Bus) Protocol() string { return b.proto }

// Info describes the bus.
func (b *Bus) Info() can.BusInfo {
	return can.BusInfo{Name: b.name + " (AT MA)", Bitrate: b.cfg.Bitrate}
}

// Recv returns the next frame the adapter printed.
func (b *Bus) Recv(ctx context.Context, timeout time.Duration) (can.Frame, error) {
	select {
	case f := <-b.frames:
		return f, nil
	default:
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case f := <-b.frames:
		return f, nil
	case <-b.done:
		return can.Frame{}, can.ErrClosed
	case <-t.C:
		return can.Frame{}, can.ErrTimeout
	case <-ctx.Done():
		return can.Frame{}, ctx.Err()
	}
}

// Send sends a J1939 request through the adapter's J1939 support. Flow
// control of the transport protocol is dropped: the adapter negotiates
// the multi-packet answers to its requests by itself. Anything else
// returns ErrListenOnly.
func (b *Bus) Send(ctx context.Context, f can.Frame) error {
	if !b.native || !f.Ext {
		return ErrListenOnly
	}
	switch byte(f.ID >> 16) {
	case 0xEA: // request
		if f.Len < 3 {
			return errors.New("elm327: a J1939 request has three data bytes")
		}
		pgn := uint32(f.Data[0]) | uint32(f.Data[1])<<8 | uint32(f.Data[2])<<16
		dst := byte(f.ID >> 8)
		return b.do(ctx, func() error { return b.request(ctx, pgn, dst) })
	case 0xEC: // TP.CM: clear to send, end of message
		return nil
	}
	return ErrListenOnly
}

// Voltage reads the supply voltage. While the bus is open the monitor
// has to stop for it, so a value is kept for 20 seconds.
func (b *Bus) Voltage(ctx context.Context) (float64, error) {
	b.voltMu.Lock()
	if b.volt > 0 && time.Since(b.voltAt) < 20*time.Second {
		v := b.volt
		b.voltMu.Unlock()
		return v, nil
	}
	b.voltMu.Unlock()
	var v float64
	err := b.do(ctx, func() error {
		lines, err := b.dev.cmdLocked(context.WithoutCancel(ctx), "ATRV", 2*time.Second)
		if err != nil {
			return err
		}
		v, err = parseVoltage(lines)
		return err
	})
	if err != nil {
		return 0, err
	}
	b.voltMu.Lock()
	b.volt, b.voltAt = v, time.Now()
	b.voltMu.Unlock()
	return v, nil
}

// Close stops the monitor. The device stays open.
func (b *Bus) Close() error {
	b.once.Do(func() {
		close(b.quit)
		select {
		case <-b.done:
		case <-time.After(3 * time.Second):
		}
		journal.Infof(b.log, "elm", "CAN bus closed: %d frames heard, %d damaged lines, BUFFER FULL %d times, %d frames not taken in time",
			b.heard.Load(), b.junk.Load(), b.full.Load(), b.dropped.Load())
	})
	return nil
}

// exec runs a command unless its caller gave up waiting.
func (c busCmd) exec() {
	if err := c.ctx.Err(); err != nil {
		c.done <- err
		return
	}
	c.done <- c.run()
}

// do runs fn in the worker, with the monitor stopped. Commands to the
// adapter in fn must not stop half way on a cancelled context (the rest
// of the answer would end up in the next one): they use
// context.WithoutCancel, and only waits that stop the adapter properly
// (exchange) follow ctx.
func (b *Bus) do(ctx context.Context, fn func() error) error {
	c := busCmd{ctx: ctx, run: fn, done: make(chan error, 1)}
	select {
	case b.cmds <- c:
	case <-b.done:
		return can.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-c.done:
		return err
	case <-b.done:
		return can.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *Bus) closing() bool {
	select {
	case <-b.quit:
		return true
	default:
		return false
	}
}

// stopWanted tells the monitor to make way.
func (b *Bus) stopWanted() bool { return len(b.cmds) > 0 || b.closing() }

func (b *Bus) warnOnce(key, format string, args ...any) {
	if !b.warned[key] {
		b.warned[key] = true
		journal.Warnf(b.log, "elm", format, args...)
	}
}

// run owns the device: it monitors the bus and runs the commands in
// between.
func (b *Bus) run() {
	defer close(b.done)
	d := b.dev
	d.mu.Lock()
	defer d.mu.Unlock()
	quick := 0
	for {
		select {
		case <-b.quit:
			return
		case c := <-b.cmds:
			c.exec()
			continue
		default:
		}
		if b.monErr != nil {
			select {
			case <-b.quit:
				return
			case c := <-b.cmds:
				c.exec()
			}
			continue
		}
		start, before := time.Now(), b.heard.Load()
		why, err := b.monitor()
		if err != nil {
			journal.Warnf(b.log, "elm", "the adapter stopped answering: %v", err)
			return
		}
		if why == "" {
			continue // stopped for a command
		}
		u := strings.ToUpper(why)
		switch {
		case strings.Contains(u, "BUFFER FULL"):
			b.full.Add(1)
			b.warnOnce("full", "BUFFER FULL: the adapter cannot print every frame of this bus; some are lost (a higher serial speed helps, if the adapter has one)")
			quick = 0
			continue
		case u == "?":
			b.monErr = errors.New("elm327: the adapter does not know AT MA")
			journal.Warnf(b.log, "elm", "the adapter does not know AT MA: it cannot listen to the bus")
			continue
		}
		b.warnOnce("end:"+u, "the monitor stopped: %s", why)
		if time.Since(start) < 300*time.Millisecond && b.heard.Load() == before {
			quick++
		} else {
			quick = 0
		}
		if quick >= 3 {
			// CAN ERROR again and again: a wrong bit rate or no bus. Do
			// not keep the adapter busy restarting.
			select {
			case <-b.quit:
				return
			case <-time.After(time.Second):
			}
		}
	}
}

func isTimeout(err error) bool {
	return errors.Is(err, ErrTimeout) || errors.Is(err, serial.ErrTimeout)
}

// lines calls fn for each complete line in the buffer and reports
// whether a prompt ended them.
func (d *Device) lines(fn func(string)) bool {
	for {
		i := bytes.IndexAny(d.buf, "\r\n>")
		if i < 0 {
			return false
		}
		line := strings.TrimSpace(strings.ReplaceAll(string(d.buf[:i]), "\x00", ""))
		prompt := d.buf[i] == '>'
		d.buf = append(d.buf[:0], d.buf[i+1:]...)
		if line != "" {
			fn(line)
		}
		if prompt {
			return true
		}
	}
}

// monitor runs AT MA until a command is waiting (it returns "") or the
// adapter ends the monitor itself (it returns the lines that said why).
func (b *Bus) monitor() (string, error) {
	d := b.dev
	d.buf = d.buf[:0]
	if _, err := d.port.Write([]byte("ATMA\r")); err != nil {
		return "", err
	}
	tmp := make([]byte, 2048)
	var status []string
	take := func(line string) {
		if !b.take(line) && !strings.EqualFold(strings.ReplaceAll(line, " ", ""), "ATMA") {
			if len(status) < 4 {
				status = append(status, line)
			}
		}
	}
	for {
		if d.lines(take) {
			if len(status) == 0 {
				status = append(status, "(no reason given)")
			}
			return strings.Join(status, " "), nil
		}
		if b.stopWanted() {
			return "", b.stop(func(line string) { b.take(line) })
		}
		_ = d.port.SetReadTimeout(30 * time.Millisecond)
		n, err := d.port.Read(tmp)
		if n > 0 {
			d.buf = append(d.buf, tmp[:n]...)
		}
		if err != nil && !isTimeout(err) {
			return "", err
		}
	}
}

// stop ends the monitor or a wait for answers and brings the adapter
// back to its prompt. Any character stops it and is thrown away; a space
// is used, because an adapter that already stopped ignores spaces, while
// a lone carriage return would repeat the last command (AT MA, or a
// request). The lines printed until the prompt go to sink.
func (b *Bus) stop(sink func(string)) error {
	d := b.dev
	tmp := make([]byte, 2048)
	for try := 0; try < 2; try++ {
		if _, err := d.port.Write([]byte(" ")); err != nil {
			return err
		}
		end := time.Now().Add(1500 * time.Millisecond)
		for time.Now().Before(end) {
			if d.lines(sink) {
				b.settle()
				return nil
			}
			_ = d.port.SetReadTimeout(30 * time.Millisecond)
			n, err := d.port.Read(tmp)
			if n > 0 {
				d.buf = append(d.buf, tmp[:n]...)
			}
			if err != nil && !isTimeout(err) {
				return err
			}
		}
	}
	journal.Warnf(b.log, "elm", "the adapter did not stop listening")
	d.resyncLocked()
	return ErrNoPrompt
}

// settle reads and drops what still comes after a prompt (normally
// nothing), so that it does not end up in the next answer.
func (b *Bus) settle() {
	d := b.dev
	tmp := make([]byte, 512)
	end := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(end) {
		_ = d.port.SetReadTimeout(40 * time.Millisecond)
		if n, _ := d.port.Read(tmp); n == 0 {
			break
		}
	}
	d.buf = d.buf[:0]
}

// take turns a printed line into a frame. It reports whether the line
// was bus data: a frame, a byte count, a damaged frame.
func (b *Bus) take(line string) bool {
	f, count, ok := parseLine(line, b.cfg.J1939)
	switch {
	case ok:
		b.push(f)
		return true
	case count > 0:
		return true
	case corrupt(line):
		b.junk.Add(1)
		return true
	}
	return false
}

func (b *Bus) push(f can.Frame) {
	f.Time = time.Now()
	select {
	case b.frames <- f:
		b.heard.Add(1)
	default:
		b.dropped.Add(1)
	}
}

// requestWait bounds one J1939 request: the adapter waits a second after
// the last answer, and keeps waiting while a group that is also
// broadcast (DM1) keeps coming.
var requestWait = 2500 * time.Millisecond

// request sends a J1939 request through the adapter (the worker holds
// the device). The adapter takes the PGN most significant byte first
// and reverses it itself.
func (b *Bus) request(ctx context.Context, pgn uint32, dst byte) error {
	d := b.dev
	if dst != b.dst {
		if _, err := d.cmdLocked(context.WithoutCancel(ctx), fmt.Sprintf("ATSHEA%02XF9", dst), 2*time.Second); err != nil {
			return fmt.Errorf("elm327: J1939 request header: %w", err)
		}
		b.dst = dst
	}
	lines, err := b.exchange(ctx, fmt.Sprintf("%06X", pgn), requestWait)
	if err != nil {
		return err
	}
	count := 0
	for _, l := range lines {
		f, n, ok := parseLine(l, true)
		if n > 0 {
			count = n
			continue
		}
		if !ok {
			continue
		}
		// A multi-packet answer is printed as its byte count and the
		// data transfer packets; the announcement (TP.CM) with the PGN
		// is not shown. It is made up again, so that the packets are
		// put together like any others.
		if count > 0 && byte(f.ID>>16) == 0xEB && f.Len == 8 && f.Data[0] == 1 {
			b.push(announce(f, count, pgn))
			count = 0
		}
		b.push(f)
	}
	if err := lineError(lines); err != nil && !errors.Is(err, ErrNoData) && !strings.HasPrefix(err.Error(), "elm327: STOPPED") {
		return err
	}
	return nil
}

// announce makes up the TP.CM that announced a multi-packet message:
// RTS to the adapter, or BAM to everybody.
func announce(dt can.Frame, size int, pgn uint32) can.Frame {
	dst, src := byte(dt.ID>>8), byte(dt.ID)
	ctrl := byte(16)
	if dst == 0xFF {
		ctrl = 32
	}
	packets := (size + 6) / 7
	id := uint32(7)<<26 | uint32(0xEC)<<16 | uint32(dst)<<8 | uint32(src)
	return can.NewFrame(id, true, []byte{ctrl, byte(size), byte(size >> 8), byte(packets), 0xFF, byte(pgn), byte(pgn >> 8), byte(pgn >> 16)})
}

// exchange sends a command and returns the lines until the prompt; at
// the deadline it stops the adapter.
func (b *Bus) exchange(ctx context.Context, cmd string, wait time.Duration) ([]string, error) {
	d := b.dev
	d.buf = d.buf[:0]
	journal.Tx(b.log, "elm", "", nil, cmd)
	if _, err := d.port.Write([]byte(cmd + "\r")); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	tmp := make([]byte, 2048)
	var lines []string
	add := func(l string) { lines = append(lines, l) }
	for {
		if d.lines(add) {
			b.logRx(lines)
			return lines, nil
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			err := b.stop(add)
			b.logRx(lines)
			return lines, err
		}
		_ = d.port.SetReadTimeout(50 * time.Millisecond)
		n, err := d.port.Read(tmp)
		if n > 0 {
			d.buf = append(d.buf, tmp[:n]...)
		}
		if err != nil && !isTimeout(err) {
			return lines, err
		}
	}
}

func (b *Bus) logRx(lines []string) {
	if len(lines) > 24 {
		journal.Rx(b.log, "elm", "", nil, strings.Join(lines[:24], " | ")+fmt.Sprintf(" | ... (%d lines)", len(lines)))
		return
	}
	journal.Rx(b.log, "elm", "", nil, strings.Join(lines, " | "))
}

// parseLine reads a line the adapter printed while listening or
// answering a J1939 request: an 11-bit identifier (three digits) or a
// 29-bit one (four bytes), then the data, with or without spaces; the
// J1939 form "priority PGN source data" (AT JHF1); "RTR" for a remote
// frame. In J1939 mode a line of three digits alone is the byte count
// of a multi-packet message; it is returned as count.
func parseLine(line string, j1939 bool) (f can.Frame, count int, ok bool) {
	u := strings.ToUpper(strings.TrimSpace(line))
	if u == "" || corrupt(u) {
		return f, 0, false
	}
	toks := strings.Fields(u)
	if len(toks) >= 3 && len(toks[0]) == 1 && len(toks[1]) == 5 && len(toks[2]) == 2 {
		prio, err1 := strconv.ParseUint(toks[0], 16, 8)
		pg, err2 := strconv.ParseUint(toks[1], 16, 32)
		sa, err3 := strconv.ParseUint(toks[2], 16, 8)
		data, err4 := hexutil.Parse(strings.Join(toks[3:], ""))
		if err1 == nil && err2 == nil && err3 == nil && err4 == nil && prio <= 7 && pg <= 0x3FFFF && len(data) <= 8 {
			return can.NewFrame(uint32(prio)<<26|uint32(pg)<<8|uint32(sa), true, data), 0, true
		}
		return f, 0, false
	}
	rtr := false
	if n := len(toks); n > 1 && toks[n-1] == "RTR" {
		rtr, toks = true, toks[:n-1]
	}
	s := strings.Join(toks, "")
	if s == "" || !isHexDigits(s) {
		return f, 0, false
	}
	if j1939 && len(s) == 3 && !rtr {
		n, _ := strconv.ParseUint(s, 16, 16)
		return f, int(n), false
	}
	idLen := 8
	if len(s)%2 == 1 {
		idLen = 3
	} else if len(s) < 8 {
		return f, 0, false
	}
	if len(s) < idLen {
		return f, 0, false
	}
	id, err := strconv.ParseUint(s[:idLen], 16, 32)
	if err != nil || idLen == 3 && id > 0x7FF || id > 0x1FFFFFFF {
		return f, 0, false
	}
	data, err := hexutil.Parse(s[idLen:])
	if err != nil || len(data) > 8 {
		return f, 0, false
	}
	f = can.NewFrame(uint32(id), idLen == 8, data)
	f.RTR = rtr
	return f, 0, true
}

func isHexDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// parseVoltage reads the answer to AT RV ("12.6V").
func parseVoltage(lines []string) (float64, error) {
	for _, l := range lines {
		var v float64
		if _, err := fmt.Sscanf(strings.TrimSuffix(strings.ToUpper(l), "V"), "%f", &v); err == nil {
			return v, nil
		}
	}
	return 0, fmt.Errorf("elm327: unexpected voltage answer %v", lines)
}
