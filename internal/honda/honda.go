// Package honda speaks the diagnostic protocol of Honda motorcycles with
// PGM-FI (Keihin control units) on the K-Line, from about 2001 to 2020,
// as enthusiasts worked it out: the HondaECU project, the
// Honda_Keihin_KLine_Protocol notes and the Arduino forum. Honda never
// published it, and it has not yet been tried on a motorcycle.
//
// A frame is a type byte (72 from the tester, 02 from the control unit,
// FE and 0E for the wake-up), the length of the whole frame, the
// payload and a checksum that makes all bytes add up to zero. The unit
// wakes up after the K-Line was held low for 70 ms and released for
// about 130 ms, then a wake-up frame and the start of the session must
// follow within two seconds.
//
// Only reading is done here: tables of values, trouble codes, clearing
// them. Writing, flashing and the security access of the control unit
// are refused.
package honda

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/kline"
)

// Frame types.
const (
	TypeWake     = 0xFE // wake-up frame from the tester
	TypeWakeAck  = 0x0E // its answer
	TypeRequest  = 0x72 // tester to control unit
	TypeResponse = 0x02 // control unit to tester
)

// Requests (the payload of a type 72 frame).
const (
	CmdTable    = 0x71 // 71 tt: read table tt
	CmdDTCNow   = 0x74 // 74 pp: page pp of the faults present now
	CmdDTCPast  = 0x73 // 73 pp: page pp of the faults stored before
	CmdClearDTC = 0x60 // 60 03: clear the stored faults (not yet checked)
)

// Baud is the speed of the K-Line.
const Baud = 10400

// Wake-up pulse: the line low, then high.
const (
	WakeLow  = 70 * time.Millisecond
	WakeHigh = 130 * time.Millisecond
)

// Errors.
var (
	ErrChecksum = errors.New("honda: bad checksum")
	ErrNoAnswer = errors.New("honda: the control unit does not answer")
	// ErrRefused is returned for requests that write, flash or unlock
	// the control unit.
	ErrRefused = errors.New("honda: this request writes to the control unit or unlocks it; the program does not send it")
)

// Checksum returns the byte that makes the bytes of a frame add up to
// zero.
func Checksum(b []byte) byte {
	var s byte
	for _, v := range b {
		s += v
	}
	return -s
}

// Encode builds a frame: type, length of the whole frame, payload,
// checksum.
func Encode(typ byte, payload []byte) []byte {
	f := make([]byte, 0, len(payload)+3)
	f = append(f, typ, byte(len(payload)+3))
	f = append(f, payload...)
	return append(f, Checksum(f))
}

// Decode checks a complete frame and returns its type and payload.
func Decode(f []byte) (typ byte, payload []byte, err error) {
	if len(f) < 3 || int(f[1]) != len(f) {
		return 0, nil, fmt.Errorf("honda: bad frame % X", f)
	}
	if Checksum(f[:len(f)-1]) != f[len(f)-1] {
		return 0, nil, fmt.Errorf("%w in % X", ErrChecksum, f)
	}
	return f[0], f[2 : len(f)-1], nil
}

// Refused tells whether a request payload writes, flashes or unlocks the
// control unit: security access (27), erasing and writing (7D, 7E),
// reading the flash memory (82), the write mode (00 F1). The program
// only reads.
func Refused(payload []byte) bool {
	if len(payload) == 0 {
		return false
	}
	switch payload[0] {
	case 0x27, 0x7D, 0x7E, 0x82:
		return true
	case 0x00:
		return len(payload) > 1 && payload[1] != 0xF0
	}
	return false
}

// Timing of the control unit's answers (the K-Line adds its latency).
var (
	firstByte = 300 * time.Millisecond
	nextByte  = 30 * time.Millisecond
	// gap is the pause before a new request.
	gap = 20 * time.Millisecond
)

// Link is a diagnostic session with the control unit.
type Link struct {
	line kline.Line
	log  journal.Logger
	mu   sync.Mutex
	last time.Time
	// awake is false after the unit stopped answering: the next request
	// wakes it up again.
	awake bool
}

// Open wakes the control unit up and starts the session.
func Open(ctx context.Context, line kline.Line, log journal.Logger) (*Link, error) {
	l := &Link{line: line, log: journal.Or(log)}
	if err := l.wake(ctx); err != nil {
		return nil, err
	}
	return l, nil
}

// Name describes the link.
func (l *Link) Name() string { return fmt.Sprintf("Honda K-Line, %d baud, on %s", Baud, l.line.Name()) }

// wake sends the wake-up pulse and frame and starts the session
// (72 05 00 F0, answered 02 04 00 FA).
func (l *Link) wake(ctx context.Context) error {
	if err := l.line.SetBaud(Baud); err != nil {
		return err
	}
	if err := l.line.WakeUp(WakeLow, WakeHigh); err != nil {
		return err
	}
	if err := l.line.Send(Encode(TypeWake, []byte{TypeRequest}), 0); err != nil {
		return err
	}
	// Some units answer the wake-up frame (0E 04 72 7C), others do not.
	if typ, _, err := l.recv(ctx, 200*time.Millisecond); err == nil {
		journal.Infof(l.log, "honda", "wake-up answered (type %02X)", typ)
	}
	l.awake = true
	payload, err := l.exchange(ctx, []byte{0x00, 0xF0})
	if err != nil {
		l.awake = false
		return fmt.Errorf("honda: no answer to the start of the session: %w", err)
	}
	if len(payload) < 1 || payload[0] != 0x00 {
		l.awake = false
		return fmt.Errorf("honda: unexpected answer % X to the start of the session", payload)
	}
	journal.Infof(l.log, "honda", "session started")
	return nil
}

// recv reads one frame.
func (l *Link) recv(ctx context.Context, first time.Duration) (byte, []byte, error) {
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}
	b0, err := l.line.RecvByte(first)
	if err != nil {
		return 0, nil, err
	}
	n, err := l.line.RecvByte(nextByte)
	if err != nil {
		return 0, nil, err
	}
	if n < 3 {
		l.line.Drain()
		return 0, nil, fmt.Errorf("honda: bad length %d after %02X", n, b0)
	}
	f := []byte{b0, n}
	for len(f) < int(n) {
		b, err := l.line.RecvByte(nextByte)
		if err != nil {
			return 0, nil, fmt.Errorf("honda: frame cut after % X: %w", f, err)
		}
		f = append(f, b)
	}
	typ, payload, err := Decode(f)
	if err != nil {
		l.line.Drain()
		return 0, nil, err
	}
	journal.Rx(l.log, "honda", "", f, "")
	return typ, payload, nil
}

// exchange sends a request and returns the payload of the answer.
func (l *Link) exchange(ctx context.Context, payload []byte) ([]byte, error) {
	if wait := gap - time.Since(l.last); wait > 0 {
		time.Sleep(wait)
	}
	f := Encode(TypeRequest, payload)
	journal.Tx(l.log, "honda", "", f, "")
	l.line.Drain()
	if err := l.line.Send(f, 0); err != nil {
		return nil, err
	}
	defer func() { l.last = time.Now() }()
	for {
		typ, resp, err := l.recv(ctx, firstByte)
		if err != nil {
			if errors.Is(err, kline.ErrTimeout) {
				return nil, ErrNoAnswer
			}
			return nil, err
		}
		if typ == TypeResponse {
			return resp, nil
		}
		// Anything else (a late answer to the wake-up) is skipped.
	}
}

// Request sends a request and returns the payload of the answer. A unit
// that stopped answering (it falls asleep without requests) is woken up
// and asked again once. Requests that write or unlock are refused.
func (l *Link) Request(ctx context.Context, payload []byte) ([]byte, error) {
	if Refused(payload) {
		return nil, ErrRefused
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.awake {
		resp, err := l.exchange(ctx, payload)
		if err == nil || ctx.Err() != nil || !errors.Is(err, ErrNoAnswer) && !errors.Is(err, ErrChecksum) {
			return resp, err
		}
		journal.Warnf(l.log, "honda", "no answer to % X: waking the control unit up again", payload)
		l.awake = false
	}
	// The unit notices a new wake-up only after a quiet line.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(300 * time.Millisecond):
	}
	if err := l.wake(ctx); err != nil {
		return nil, err
	}
	return l.exchange(ctx, payload)
}

// Table reads a table of values (71 tt). The answer repeats 71 and the
// table number before the data.
func (l *Link) Table(ctx context.Context, table byte) ([]byte, error) {
	resp, err := l.Request(ctx, []byte{CmdTable, table})
	if err != nil {
		return nil, err
	}
	if len(resp) < 2 || resp[0] != CmdTable || resp[1] != table {
		return nil, fmt.Errorf("honda: unexpected answer % X to table %02X", resp, table)
	}
	return resp[2:], nil
}

// Close ends the session (the unit falls asleep by itself).
func (l *Link) Close() error { return nil }
