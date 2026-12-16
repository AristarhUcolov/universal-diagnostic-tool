package elm327

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
)

// scriptPort is an adapter that answers commands from a script. A
// command whose answer has no prompt leaves the adapter "busy" until
// the next character arrives, like a real ELM327 still searching.
type scriptPort struct {
	mu         sync.Mutex
	in         strings.Builder
	out        []byte
	answers    map[string]string
	monitor    string   // printed by ATMA
	monitors   []string // printed by the next ATMAs, one each (then monitor)
	busy       bool
	monitoring bool
	cmds       []string
	timeout    time.Duration
}

func (p *scriptPort) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range b {
		if p.busy || p.monitoring {
			// Any character stops what the adapter is doing.
			p.busy, p.monitoring = false, false
			p.out = append(p.out, "STOPPED\r\r>"...)
			p.in.Reset()
			continue
		}
		if c != '\r' {
			p.in.WriteByte(c)
			continue
		}
		// Spaces are ignored, as a real adapter does.
		cmd := strings.ReplaceAll(p.in.String(), " ", "")
		p.in.Reset()
		p.cmds = append(p.cmds, cmd)
		if cmd == "ATMA" {
			out := p.monitor
			if len(p.monitors) > 0 {
				out, p.monitors = p.monitors[0], p.monitors[1:]
			}
			// An output with a prompt ended by itself (BUFFER FULL).
			p.monitoring = !strings.Contains(out, ">")
			p.out = append(p.out, out...)
			continue
		}
		a, ok := p.answers[cmd]
		if !ok {
			a = "?\r\r>"
		}
		p.out = append(p.out, a...)
		if !strings.Contains(a, ">") {
			p.busy = true
		}
	}
	return len(b), nil
}

func (p *scriptPort) Read(b []byte) (int, error) {
	deadline := time.Now().Add(p.timeout)
	for {
		p.mu.Lock()
		if len(p.out) > 0 {
			n := copy(b, p.out)
			p.out = p.out[n:]
			p.mu.Unlock()
			return n, nil
		}
		p.mu.Unlock()
		if !time.Now().Before(deadline) {
			return 0, ErrTimeout
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (p *scriptPort) SetReadTimeout(d time.Duration) error { p.timeout = d; return nil }
func (p *scriptPort) Close() error                         { return nil }
func (p *scriptPort) Name() string                         { return "script" }

func newScript(answers map[string]string) (*scriptPort, *Device) {
	p := &scriptPort{answers: answers, timeout: 100 * time.Millisecond}
	return p, &Device{port: p, log: journal.Discard}
}

// After a command without a prompt the adapter is brought back, and its
// late output does not end up in the next answer.
func TestResyncAfterNoPrompt(t *testing.T) {
	_, d := newScript(map[string]string{
		"0100": "SEARCHING...\r",
		"ATI":  "ELM327 v1.5\r\r>",
		"ATRV": "12.3V\r\r>",
	})
	ctx := context.Background()
	if _, err := d.Cmd(ctx, "0100", 300*time.Millisecond); !errors.Is(err, ErrNoPrompt) {
		t.Fatalf("got %v, want no prompt", err)
	}
	v, err := d.Voltage(ctx)
	if err != nil || v != 12.3 {
		t.Fatalf("voltage %v %v", v, err)
	}
}

// A frame the adapter marks as damaged is dropped, the others are kept.
func TestDamagedFrame(t *testing.T) {
	msgs, err := ParseLines([]string{"7E8 04 41 0C 1A F8 <DATA ERROR", "7E9 04 41 0C 1B 00"}, '6')
	if len(msgs) != 1 || msgs[0].Src != 0x7E9 {
		t.Fatalf("messages %+v", msgs)
	}
	if err == nil {
		t.Error("damaged frame not reported")
	}
	if lineError([]string{"<DATA ERROR"}) == nil {
		t.Error("an answer with only a damaged frame must be an error")
	}
}

// "Response pending" without the final answer: the channel listens on
// the bus for it.
func TestResponsePendingListens(t *testing.T) {
	p, d := newScript(map[string]string{"22F190": "7E8 03 7F 22 78 \r\r>"})
	p.monitor = "7E8 03 7F 22 78\r7E8 06 62 F1 90 41 42 43\r"
	ch := &Channel{d: d, proto: '6', Timeout: time.Second}
	ctx := context.Background()
	resp, err := diag.Request(ctx, ch, []byte{0x22, 0xF1, 0x90}, diag.DefaultTiming())
	if err != nil {
		t.Fatal(err)
	}
	if string(resp[3:]) != "ABC" {
		t.Fatalf("answer % X", resp)
	}
	// The monitor was stopped and the adapter is usable again.
	p.answers["ATRV"] = "12.0V\r\r>"
	if v, err := d.Voltage(ctx); err != nil || v != 12 {
		t.Fatalf("after listening: %v %v", v, err)
	}
}

// An adapter that takes only three header bytes gets the 29-bit
// priority with AT CP.
func TestHeaderPriorityFallback(t *testing.T) {
	ok := "OK\r\r>"
	p, d := newScript(map[string]string{"ATD": ok, "ATE0": ok, "ATL0": ok, "ATS1": ok, "ATH1": ok, "ATAT1": ok,
		"ATCAF1": ok, "ATSP7": ok, "ATCP18": ok, "ATSHDA10F1": ok, "ATCRA18DAF110": ok})
	_, err := d.Open(context.Background(), Spec{Proto: '7', Header: "18DA10F1", RxFilter: "18DAF110"})
	if err != nil {
		t.Fatal(err)
	}
	want := "ATSH18DA10F1 ATCP18 ATSHDA10F1"
	if got := strings.Join(p.cmds, " "); !strings.Contains(got, want) {
		t.Fatalf("commands %q", got)
	}
}

func TestProbe(t *testing.T) {
	p, _ := newScript(map[string]string{"ATI": "ELM327 v1.5\r\r>", "": "?\r\r>"})
	if !Probe(context.Background(), p) {
		t.Fatal("adapter not found")
	}
	garbage := &scriptPort{answers: map[string]string{}, timeout: 50 * time.Millisecond}
	garbage.answers["ATI"] = "\xf0\x0f\x80"
	if Probe(context.Background(), garbage) {
		t.Fatal("garbage taken for an adapter")
	}
}
