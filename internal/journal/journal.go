// Package journal records everything that happens on the diagnostic
// link: raw bytes and frames in both directions, protocol events and
// errors. Entries go to an in-memory ring (for the user interface), to
// live subscribers (the bus monitor) and optionally to a JSON-lines file
// so that a session can be reviewed or shared later.
package journal

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
)

// Kind classifies an entry.
type Kind string

const (
	TX    Kind = "tx"    // bytes or a message sent to the vehicle
	RX    Kind = "rx"    // bytes or a message received from the vehicle
	Info  Kind = "info"  // protocol event (init done, ECU found...)
	Warn  Kind = "warn"  // something unexpected but recoverable
	Error Kind = "error" // an operation failed
)

// Entry is one journal record.
type Entry struct {
	Seq   uint64    `json:"seq"`
	Time  time.Time `json:"time"`
	Kind  Kind      `json:"kind"`
	Layer string    `json:"layer"`          // serial, kline, can, isotp, kwp, uds, obd, elm, app...
	Addr  string    `json:"addr,omitempty"` // address or CAN id when relevant
	Data  []byte    `json:"-"`
	Hex   string    `json:"hex,omitempty"`
	Text  string    `json:"text,omitempty"`
}

// Logger receives entries. Every transport and protocol layer accepts a
// Logger; nil is allowed and means "discard".
type Logger interface {
	Log(Entry)
}

type discard struct{}

func (discard) Log(Entry) {}

// Discard is a Logger that drops everything.
var Discard Logger = discard{}

// Or returns l, or Discard when l is nil.
func Or(l Logger) Logger {
	if l == nil {
		return Discard
	}
	return l
}

// Tx logs bytes sent at the given layer.
func Tx(l Logger, layer, addr string, data []byte, text string) {
	if l == nil {
		return
	}
	l.Log(Entry{Kind: TX, Layer: layer, Addr: addr, Data: data, Text: text})
}

// Rx logs bytes received at the given layer.
func Rx(l Logger, layer, addr string, data []byte, text string) {
	if l == nil {
		return
	}
	l.Log(Entry{Kind: RX, Layer: layer, Addr: addr, Data: data, Text: text})
}

// Infof logs an informational event.
func Infof(l Logger, layer, format string, args ...any) {
	if l == nil {
		return
	}
	l.Log(Entry{Kind: Info, Layer: layer, Text: fmt.Sprintf(format, args...)})
}

// Warnf logs a recoverable problem.
func Warnf(l Logger, layer, format string, args ...any) {
	if l == nil {
		return
	}
	l.Log(Entry{Kind: Warn, Layer: layer, Text: fmt.Sprintf(format, args...)})
}

// Errorf logs a failure.
func Errorf(l Logger, layer, format string, args ...any) {
	if l == nil {
		return
	}
	l.Log(Entry{Kind: Error, Layer: layer, Text: fmt.Sprintf(format, args...)})
}

// Journal is the concrete store used by the application.
type Journal struct {
	mu      sync.Mutex
	seq     uint64
	ring    []Entry
	start   int // index of the oldest entry
	count   int
	subs    map[int]chan Entry
	nextSub int
	dropped uint64
	// The file is written by a goroutine of its own, so that a slow disk
	// (a synchronised OneDrive folder, an antivirus scan) never holds up
	// the vehicle link: a control unit drops a multi-frame answer when
	// our flow control comes more than 75 ms late (ISO 15765-4).
	fileQ chan fileItem // entries waiting for the disk; nil without a file
	wdone chan struct{} // closed when the writer has finished
	lost  uint64        // entries the queue had no room for

	fmu     sync.Mutex // the writer's state below
	file    *os.File
	buf     *bufio.Writer
	enc     *json.Encoder
	path    string
	base    string // first file of the session; later parts add -2, -3...
	part    int
	written int64
}

// fileItem is an entry for the file, or a request to flush it.
type fileItem struct {
	e     Entry
	flush chan struct{}
}

// fileQueue is how many entries may wait for a slow disk before new
// ones are left out of the file (they stay in the in-memory ring).
var fileQueue = 16384

// MaxFileSize is the size at which the journal continues in a new file,
// so that a long recording session never fills the disk with one file
// nobody can open.
var MaxFileSize int64 = 64 << 20

// New creates a journal that keeps the last capacity entries in memory.
func New(capacity int) *Journal {
	if capacity < 16 {
		capacity = 16
	}
	return &Journal{ring: make([]Entry, capacity), subs: map[int]chan Entry{}}
}

// Log stores the entry, assigning its sequence number and time.
func (j *Journal) Log(e Entry) {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	if len(e.Data) > 0 {
		e.Data = append([]byte(nil), e.Data...)
		if e.Hex == "" {
			e.Hex = hexutil.Format(e.Data)
		}
	}
	j.mu.Lock()
	j.seq++
	e.Seq = j.seq
	idx := (j.start + j.count) % len(j.ring)
	if j.count < len(j.ring) {
		j.count++
	} else {
		j.start = (j.start + 1) % len(j.ring)
	}
	j.ring[idx] = e
	for _, ch := range j.subs {
		select {
		case ch <- e:
		default:
			j.dropped++
		}
	}
	if j.fileQ != nil {
		select {
		case j.fileQ <- fileItem{e: e}:
		default:
			j.lost++
		}
	}
	j.mu.Unlock()
}

// Since returns up to limit entries with a sequence number above seq,
// oldest first. limit <= 0 means no limit.
func (j *Journal) Since(seq uint64, limit int) []Entry {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []Entry
	for i := 0; i < j.count; i++ {
		e := j.ring[(j.start+i)%len(j.ring)]
		if e.Seq > seq {
			out = append(out, e)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// Last returns the sequence number of the newest entry.
func (j *Journal) Last() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.seq
}

// Subscribe returns a channel that receives every new entry. Slow
// subscribers lose entries rather than blocking the vehicle link.
func (j *Journal) Subscribe(buffer int) (int, <-chan Entry) {
	if buffer < 1 {
		buffer = 256
	}
	ch := make(chan Entry, buffer)
	j.mu.Lock()
	j.nextSub++
	id := j.nextSub
	j.subs[id] = ch
	j.mu.Unlock()
	return id, ch
}

// Unsubscribe stops delivery to the subscription and closes its channel.
func (j *Journal) Unsubscribe(id int) {
	j.mu.Lock()
	if ch, ok := j.subs[id]; ok {
		delete(j.subs, id)
		close(ch)
	}
	j.mu.Unlock()
}

// Dropped reports how many entries slow subscribers missed.
func (j *Journal) Dropped() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.dropped
}

// Clear empties the in-memory ring (the file, if any, is kept).
func (j *Journal) Clear() {
	j.mu.Lock()
	j.start, j.count = 0, 0
	j.mu.Unlock()
}

// OpenFile starts appending entries to a JSON-lines file.
func (j *Journal) OpenFile(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	var size int64
	if st, err := f.Stat(); err == nil {
		size = st.Size()
	}
	_ = j.CloseFile()
	j.fmu.Lock()
	j.base, j.part = path, 1
	j.useLocked(f, path, size)
	j.fmu.Unlock()
	q := make(chan fileItem, fileQueue)
	done := make(chan struct{})
	j.mu.Lock()
	j.fileQ, j.wdone, j.lost = q, done, 0
	j.mu.Unlock()
	go j.writer(q, done)
	return nil
}

// writer puts queued entries into the file. They go through a buffer
// that is flushed every second, at once after warnings and errors, and
// when asked to.
func (j *Journal) writer(q chan fileItem, done chan struct{}) {
	defer close(done)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	dirty := false
	flush := func() {
		j.noteLostLocked()
		if j.buf != nil {
			_ = j.buf.Flush()
		}
		dirty = false
	}
	for {
		select {
		case it, ok := <-q:
			if !ok {
				j.fmu.Lock()
				flush()
				j.fmu.Unlock()
				return
			}
			j.fmu.Lock()
			if it.flush != nil {
				flush()
				j.fmu.Unlock()
				close(it.flush)
				continue
			}
			j.writeLocked(it.e)
			dirty = true
			if it.e.Kind == Warn || it.e.Kind == Error {
				flush()
			}
			j.fmu.Unlock()
		case <-t.C:
			if dirty {
				j.fmu.Lock()
				flush()
				j.fmu.Unlock()
			}
		}
	}
}

// noteLostLocked records in the file how many entries had to be left
// out of it.
func (j *Journal) noteLostLocked() {
	j.mu.Lock()
	n := j.lost
	j.lost = 0
	j.mu.Unlock()
	if n > 0 && j.enc != nil {
		j.writeLocked(Entry{Time: time.Now(), Kind: Warn, Layer: "journal",
			Text: fmt.Sprintf("%d entries are missing from this file: the disk was too slow (they were shown on screen)", n)})
	}
}

func (j *Journal) useLocked(f *os.File, path string, size int64) {
	j.file, j.path, j.written = f, path, size
	j.buf = bufio.NewWriterSize(&countWriter{w: f, n: &j.written}, 64<<10)
	j.enc = json.NewEncoder(j.buf)
}

// countWriter counts the bytes that reach the file.
type countWriter struct {
	w io.Writer
	n *int64
}

// diskDelay lets tests imitate a slow disk.
var diskDelay func()

func (c *countWriter) Write(p []byte) (int, error) {
	if diskDelay != nil {
		diskDelay()
	}
	n, err := c.w.Write(p)
	*c.n += int64(n)
	return n, err
}

// writeLocked writes one entry to the file, moving to the next part when
// the file is full.
func (j *Journal) writeLocked(e Entry) {
	if j.enc == nil {
		return
	}
	if j.written+int64(j.buf.Buffered()) >= MaxFileSize {
		_ = j.buf.Flush()
		_ = j.file.Close()
		j.part++
		ext := filepath.Ext(j.base)
		next := strings.TrimSuffix(j.base, ext) + "-" + strconv.Itoa(j.part) + ext
		f, err := os.OpenFile(next, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			j.file, j.buf, j.enc, j.path = nil, nil, nil, ""
			return
		}
		j.useLocked(f, next, 0)
	}
	_ = j.enc.Encode(e)
}

// Flush writes the entries logged so far to the file.
func (j *Journal) Flush() error {
	done := make(chan struct{})
	deadline := time.Now().Add(5 * time.Second)
	for {
		j.mu.Lock()
		if j.fileQ == nil {
			j.mu.Unlock()
			return nil
		}
		select {
		case j.fileQ <- fileItem{flush: done}:
			j.mu.Unlock()
			select {
			case <-done:
				return nil
			case <-time.After(time.Until(deadline)):
				return fmt.Errorf("journal: the disk does not answer")
			}
		default:
		}
		j.mu.Unlock()
		if time.Now().After(deadline) {
			return fmt.Errorf("journal: the disk does not answer")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (j *Journal) closeFileLocked() error {
	if j.file == nil {
		return nil
	}
	err := j.buf.Flush()
	if cerr := j.file.Close(); err == nil {
		err = cerr
	}
	j.file, j.buf, j.enc, j.path = nil, nil, nil, ""
	return err
}

// FilePath returns the current log file, if any.
func (j *Journal) FilePath() string {
	j.fmu.Lock()
	defer j.fmu.Unlock()
	return j.path
}

// CloseFile writes what is still queued and stops writing to the file.
func (j *Journal) CloseFile() error {
	j.mu.Lock()
	q, done := j.fileQ, j.wdone
	j.fileQ, j.wdone = nil, nil
	if q != nil {
		close(q)
	}
	j.mu.Unlock()
	if done != nil {
		<-done
	}
	j.fmu.Lock()
	defer j.fmu.Unlock()
	return j.closeFileLocked()
}

// WriteCSV exports the in-memory entries as CSV.
func (j *Journal) WriteCSV(w io.Writer) error {
	entries := j.Since(0, 0)
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"seq", "time", "kind", "layer", "addr", "hex", "text"}); err != nil {
		return err
	}
	for _, e := range entries {
		rec := []string{
			strconv.FormatUint(e.Seq, 10),
			e.Time.Format("2006-01-02 15:04:05.000"),
			string(e.Kind), e.Layer, e.Addr, e.Hex, e.Text,
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// Prefixed wraps a logger and fills in the layer when it is empty.
type Prefixed struct {
	L     Logger
	Layer string
}

// Log implements Logger.
func (p Prefixed) Log(e Entry) {
	if e.Layer == "" {
		e.Layer = p.Layer
	}
	Or(p.L).Log(e)
}
