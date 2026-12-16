package elm327

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
)

// Answer is one message returned by an emulator backend.
type Answer struct {
	Src  uint32 // CAN id (7E8) or K-Line source address (0x10)
	Data []byte
}

// Backend executes the requests an emulated ELM327 receives.
type Backend interface {
	// Transact sends one request. header is the value set with ATSH
	// (nil for the OBD default, i.e. a functional request).
	Transact(ctx context.Context, proto byte, header []byte, data []byte) ([]Answer, error)
	// Protocol returns the protocol to report when the client asks for
	// automatic selection.
	Protocol() byte
	// Voltage returns the supply voltage for ATRV.
	Voltage() float64
}

// MonitorFrame is a frame an emulated adapter sees on the bus.
type MonitorFrame struct {
	ID   uint32
	Ext  bool
	Data []byte
}

// Monitor is implemented by backends that can show the traffic on the
// bus (AT MA). bitrate is the rate the emulated adapter listens at; at
// any other rate a real adapter reads nothing.
type Monitor interface {
	Monitor(ctx context.Context, bitrate int, emit func(MonitorFrame))
}

// J1939Message is an answer to an emulated J1939 request.
type J1939Message struct {
	PGN      uint32
	Priority byte
	Src, Dst byte
	Data     []byte
}

// J1939Backend is implemented by backends that answer J1939 requests
// (protocol A, or B set up for J1939 with AT PB 42).
type J1939Backend interface {
	RequestPGN(ctx context.Context, bitrate int, pgn uint32, dst byte) []J1939Message
}

// Emulator speaks the ELM327 command language on a byte stream.
type Emulator struct {
	be       Backend
	Version  string
	Desc     string
	echo     bool
	linefeed bool
	spaces   bool
	headers  bool
	auto     bool
	caf      bool // CAN automatic formatting
	jhf      bool // J1939 header formatting
	pbOpts   byte // protocol B options (AT PB)
	pbDiv    byte // protocol B bit rate divisor
	proto    byte
	header   []byte
	last     string

	wmu     sync.Mutex // writes of the monitor and the command loop
	mon     context.CancelFunc
	monDone chan struct{}
}

// NewEmulator creates an emulator with ELM327 v1.5 defaults.
func NewEmulator(be Backend) *Emulator {
	e := &Emulator{be: be, Version: "ELM327 v1.5", Desc: "Universal Diagnostic Tool"}
	e.reset()
	return e
}

func (e *Emulator) reset() {
	e.echo, e.linefeed, e.spaces, e.headers = true, true, true, false
	e.auto, e.proto, e.header = true, '0', nil
	e.caf, e.jhf, e.pbOpts, e.pbDiv = true, true, 0xE0, 4
}

// Serve processes commands until the stream ends or ctx is cancelled.
func (e *Emulator) Serve(ctx context.Context, rw io.ReadWriter) error {
	r := bufio.NewReader(rw)
	var line []byte
	defer e.stopMonitor(nil)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		b, err := r.ReadByte()
		if err != nil {
			return err
		}
		if e.mon != nil {
			// Any character stops the monitor and is thrown away.
			if err := e.stopMonitor(rw); err != nil {
				return err
			}
			continue
		}
		if b == '\n' {
			continue
		}
		if b != '\r' {
			line = append(line, b)
			continue
		}
		cmd := string(line)
		line = line[:0]
		if started, err := e.startMonitor(ctx, rw, cmd); err != nil {
			return err
		} else if started {
			continue
		}
		if err := e.write(rw, e.Process(ctx, cmd)); err != nil {
			return err
		}
	}
}

func (e *Emulator) write(w io.Writer, s string) error {
	e.wmu.Lock()
	defer e.wmu.Unlock()
	_, err := io.WriteString(w, s)
	return err
}

// startMonitor begins AT MA (also repeated by a lone carriage return)
// when the backend can show the bus traffic.
func (e *Emulator) startMonitor(ctx context.Context, w io.Writer, raw string) (bool, error) {
	cmd := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
	if cmd == "" {
		cmd = e.last
	}
	m, ok := e.be.(Monitor)
	if cmd != "ATMA" || !ok {
		return false, nil
	}
	e.last = cmd
	if e.echo {
		if err := e.write(w, raw+e.eol()); err != nil {
			return true, err
		}
	}
	mctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	e.mon, e.monDone = cancel, done
	p := e.current()
	br := e.bitrate(p)
	go func() {
		defer close(done)
		m.Monitor(mctx, br, func(f MonitorFrame) {
			if e.hears(p, f) && mctx.Err() == nil {
				_ = e.write(w, e.frameLine(p, f)+e.eol())
			}
		})
	}()
	return true, nil
}

// stopMonitor ends AT MA; with a writer it prints the prompt.
func (e *Emulator) stopMonitor(w io.Writer) error {
	if e.mon == nil {
		return nil
	}
	e.mon()
	<-e.monDone
	e.mon, e.monDone = nil, nil
	if w == nil {
		return nil
	}
	return e.write(w, e.eol()+">")
}

// bitrate is the CAN bit rate of a protocol.
func (e *Emulator) bitrate(p byte) int {
	switch p {
	case '6', '7':
		return 500000
	case '8', '9', 'A':
		return 250000
	case 'B':
		if e.pbDiv > 0 {
			return 500000 / int(e.pbDiv)
		}
	case 'C':
		return 50000
	}
	return 0
}

// j1939 tells whether the current protocol uses J1939 formatting.
func (e *Emulator) j1939() bool {
	p := e.current()
	return p == 'A' || p == 'B' && e.pbOpts&0x07 == 0x02
}

// hears tells whether the adapter receives a frame: the ISO 15765
// protocols take one identifier length, protocol B both when its
// options say so.
func (e *Emulator) hears(p byte, f MonitorFrame) bool {
	switch p {
	case '6', '8', 'C':
		return !f.Ext
	case '7', '9', 'A':
		return f.Ext
	case 'B':
		if e.pbOpts&0x20 != 0 {
			return true
		}
		return f.Ext == (e.pbOpts&0x80 == 0)
	}
	return false
}

// frameLine prints a frame the way the adapter shows it.
func (e *Emulator) frameLine(p byte, f MonitorFrame) string {
	if !e.headers {
		return e.hex(f.Data)
	}
	sep := ""
	if e.spaces {
		sep = " "
	}
	join := func(parts ...string) string {
		var out []string
		for _, x := range parts {
			if x != "" {
				out = append(out, x)
			}
		}
		return strings.Join(out, sep)
	}
	if !f.Ext {
		return join(fmt.Sprintf("%03X", f.ID), e.hex(f.Data))
	}
	if e.caf && e.jhf && e.j1939() {
		return join(fmt.Sprintf("%X", f.ID>>26&7), fmt.Sprintf("%05X", f.ID>>8&0x3FFFF), fmt.Sprintf("%02X", byte(f.ID)), e.hex(f.Data))
	}
	return join(e.hex([]byte{byte(f.ID >> 24), byte(f.ID >> 16), byte(f.ID >> 8), byte(f.ID)}), e.hex(f.Data))
}

func (e *Emulator) eol() string {
	if e.linefeed {
		return "\r\n"
	}
	return "\r"
}

// Process handles one command line and returns the full output
// including the prompt.
func (e *Emulator) Process(ctx context.Context, raw string) string {
	cmd := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
	var sb strings.Builder
	if e.echo {
		sb.WriteString(raw + e.eol())
	}
	if cmd == "" {
		cmd = e.last
	}
	e.last = cmd
	var lines []string
	if strings.HasPrefix(cmd, "AT") {
		lines = e.at(cmd[2:])
	} else if strings.HasPrefix(cmd, "ST") {
		lines = []string{"?"}
	} else {
		lines = e.data(ctx, cmd)
	}
	for _, l := range lines {
		sb.WriteString(l + e.eol())
	}
	sb.WriteString(e.eol() + ">")
	return sb.String()
}

func (e *Emulator) at(c string) []string {
	switch {
	case c == "Z" || c == "WS":
		e.reset()
		return []string{"", e.Version}
	case c == "D":
		e.reset()
		return []string{"OK"}
	case c == "I":
		return []string{e.Version}
	case c == "@1":
		return []string{e.Desc}
	case c == "RV":
		return []string{fmt.Sprintf("%.1fV", e.be.Voltage())}
	case c == "E0" || c == "E1":
		e.echo = c == "E1"
		return []string{"OK"}
	case c == "L0" || c == "L1":
		e.linefeed = c == "L1"
		return []string{"OK"}
	case c == "S0" || c == "S1":
		e.spaces = c == "S1"
		return []string{"OK"}
	case c == "H0" || c == "H1":
		e.headers = c == "H1"
		return []string{"OK"}
	case strings.HasPrefix(c, "SP") || strings.HasPrefix(c, "TP"):
		// "SP A" is protocol A (J1939); "SP A6" is automatic, 6 first.
		arg := c[2:]
		auto := false
		if len(arg) == 2 && arg[0] == 'A' {
			arg, auto = arg[1:], true
		}
		if len(arg) != 1 || !strings.Contains("0123456789ABC", arg) {
			return []string{"?"}
		}
		e.proto = arg[0]
		e.auto = auto || arg[0] == '0'
		return []string{"OK"}
	case c == "CAF0" || c == "CAF1":
		e.caf = c == "CAF1"
		return []string{"OK"}
	case c == "JHF0" || c == "JHF1":
		e.jhf = c == "JHF1"
		return []string{"OK"}
	case strings.HasPrefix(c, "PB"):
		v, err := hexutil.Parse(c[2:])
		if err != nil || len(v) != 2 || v[1] == 0 || v[1] > 0x40 {
			return []string{"?"}
		}
		e.pbOpts, e.pbDiv = v[0], v[1]
		return []string{"OK"}
	case c == "DP":
		name := ProtocolName(e.current())
		if e.auto {
			return []string{"AUTO, " + name}
		}
		return []string{name}
	case c == "DPN":
		p := string(e.current())
		if e.auto {
			return []string{"A" + p}
		}
		return []string{p}
	case strings.HasPrefix(c, "SH"):
		v := c[2:]
		if len(v)%2 == 1 {
			v = "0" + v // "7E0" is written with three digits
		}
		h, err := hexutil.Parse(v)
		if err != nil {
			return []string{"?"}
		}
		e.header = h
		return []string{"OK"}
	case c == "PC" || c == "FI" || c == "SI" || c == "MA":
		return []string{"OK"}
	}
	// Everything else (timeouts, flow control, filters, CAN options) is
	// accepted and ignored: the backend handles the transport itself.
	return []string{"OK"}
}

func (e *Emulator) current() byte {
	if e.proto == '0' || e.auto {
		return e.be.Protocol()
	}
	return e.proto
}

func (e *Emulator) data(ctx context.Context, cmd string) []string {
	// A trailing digit after the request is the "number of responses"
	// hint used by some apps (010C1); strip it.
	if len(cmd)%2 == 1 {
		cmd = cmd[:len(cmd)-1]
	}
	if jb, ok := e.be.(J1939Backend); ok && e.j1939() {
		return e.j1939Request(ctx, jb, cmd)
	}
	data, err := hexutil.Parse(cmd)
	if err != nil || len(data) == 0 {
		return []string{"?"}
	}
	proto := e.current()
	var lines []string
	if e.auto && e.proto == '0' {
		lines = append(lines, "SEARCHING...")
		e.proto = proto
	}
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	answers, err := e.be.Transact(tctx, proto, e.header, data)
	if err != nil || len(answers) == 0 {
		return append(lines, "NO DATA")
	}
	for _, a := range answers {
		lines = append(lines, e.format(proto, a)...)
	}
	return lines
}

func (e *Emulator) hex(b []byte) string {
	if e.spaces {
		return hexutil.Format(b)
	}
	return hexutil.Compact(b)
}

// format renders an answer the way an ELM327 prints it.
func (e *Emulator) format(proto byte, a Answer) []string {
	if !IsCAN(proto) {
		if !e.headers {
			return []string{e.hex(a.Data)}
		}
		var head []byte
		switch proto {
		case '4', '5':
			head = []byte{0x80 | byte(len(a.Data)), 0xF1, byte(a.Src)}
		case '1':
			head = []byte{0x41, 0x6B, byte(a.Src)}
		default:
			head = []byte{0x48, 0x6B, byte(a.Src)}
		}
		frame := append(head, a.Data...)
		var cs byte
		for _, v := range frame {
			cs += v
		}
		return []string{e.hex(append(frame, cs))}
	}
	id := fmt.Sprintf("%03X", a.Src)
	if Is29Bit(proto) || a.Src > 0x7FF {
		b := []byte{byte(a.Src >> 24), byte(a.Src >> 16), byte(a.Src >> 8), byte(a.Src)}
		id = e.hex(b)
	}
	sep := ""
	if e.spaces {
		sep = " "
	}
	if len(a.Data) <= 7 {
		if !e.headers {
			return []string{e.hex(a.Data)}
		}
		frame := append([]byte{byte(len(a.Data))}, a.Data...)
		for len(frame) < 8 {
			frame = append(frame, 0x00)
		}
		return []string{id + sep + e.hex(frame)}
	}
	var out []string
	if !e.headers {
		// ELM327 multi-frame format: total length, then numbered lines.
		out = append(out, fmt.Sprintf("%03X", len(a.Data)))
		chunks := [][]byte{a.Data[:min(6, len(a.Data))]}
		for i := 6; i < len(a.Data); i += 7 {
			chunks = append(chunks, a.Data[i:min(i+7, len(a.Data))])
		}
		for i, ch := range chunks {
			out = append(out, strconv.FormatInt(int64(i%16), 16)+":"+sep+e.hex(ch))
		}
		return out
	}
	ff := append([]byte{0x10 | byte(len(a.Data)>>8), byte(len(a.Data))}, a.Data[:6]...)
	out = append(out, id+sep+e.hex(ff))
	seq := byte(1)
	for i := 6; i < len(a.Data); i += 7 {
		cf := append([]byte{0x20 | seq&0x0F}, a.Data[i:min(i+7, len(a.Data))]...)
		for len(cf) < 8 {
			cf = append(cf, 0x00)
		}
		out = append(out, id+sep+e.hex(cf))
		seq++
	}
	return out
}

// j1939Request answers a J1939 request: the PGN as written (the adapter
// reverses its bytes on the bus), to the destination of the header set
// with AT SH (EA dd F9), everybody by default.
func (e *Emulator) j1939Request(ctx context.Context, jb J1939Backend, cmd string) []string {
	b, err := hexutil.Parse(cmd)
	if err != nil || len(b) < 2 || len(b) > 3 {
		return []string{"?"}
	}
	var pgn uint32
	for _, v := range b {
		pgn = pgn<<8 | uint32(v)
	}
	dst := byte(0xFF)
	if len(e.header) == 3 {
		dst = e.header[1]
	}
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	msgs := jb.RequestPGN(tctx, e.bitrate(e.current()), pgn, dst)
	if len(msgs) == 0 {
		return []string{"NO DATA"}
	}
	var lines []string
	for _, m := range msgs {
		lines = append(lines, e.j1939Lines(m)...)
	}
	return lines
}

// j1939ID builds the 29-bit identifier of a J1939 message.
func j1939ID(prio byte, pgn uint32, dst, src byte) uint32 {
	pf, ps := byte(pgn>>8), byte(pgn)
	if pf < 240 {
		ps = dst
	}
	return uint32(prio&7)<<26 | (pgn>>16&3)<<24 | uint32(pf)<<16 | uint32(ps)<<8 | uint32(src)
}

// j1939Lines prints an answer: one line, or for a multi-packet message
// its byte count and the data transfer packets (the adapter negotiates
// the transfer and does not show the announcement).
func (e *Emulator) j1939Lines(m J1939Message) []string {
	p := e.current()
	prio := m.Priority
	if prio == 0 {
		prio = 6
	}
	if len(m.Data) <= 8 {
		return []string{e.frameLine(p, MonitorFrame{ID: j1939ID(prio, m.PGN, m.Dst, m.Src), Ext: true, Data: m.Data})}
	}
	out := []string{fmt.Sprintf("%03X", len(m.Data))}
	seq := byte(1)
	for i := 0; i < len(m.Data); i += 7 {
		chunk := m.Data[i:min(i+7, len(m.Data))]
		if !e.headers {
			sep := ""
			if e.spaces {
				sep = " "
			}
			out = append(out, fmt.Sprintf("%02X:%s%s", seq, sep, e.hex(chunk)))
		} else {
			d := []byte{seq, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}
			copy(d[1:], chunk)
			out = append(out, e.frameLine(p, MonitorFrame{ID: j1939ID(7, 0xEB00, m.Dst, m.Src), Ext: true, Data: d}))
		}
		seq++
	}
	return out
}
