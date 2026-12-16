package obd

import (
	"context"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
)

// fakeChan is a functional OBD channel on CAN: every request is answered
// by the messages that answer returns, one per control unit.
type fakeChan struct {
	answer func(req []byte) []diag.Message
	queue  []diag.Message
}

func (f *fakeChan) Send(ctx context.Context, data []byte) error {
	f.queue = append(f.queue, f.answer(data)...)
	return nil
}

func (f *fakeChan) Recv(ctx context.Context, timeout time.Duration) (diag.Message, error) {
	if len(f.queue) == 0 {
		return diag.Message{}, diag.ErrTimeout
	}
	m := f.queue[0]
	f.queue = f.queue[1:]
	return m, nil
}

func (f *fakeChan) Info() diag.ChannelInfo { return diag.ChannelInfo{CAN: true, Functional: true} }
func (f *fakeChan) Close() error           { return nil }

func msg(src uint32, hex string) diag.Message {
	return diag.Message{Src: src, Data: hexutil.MustParse(hex)}
}

// twoUnits answers like an engine (7E8) and a separate unit (7E9) that
// both support PID 01; they disagree about the catalyst monitor.
func twoUnits(req []byte) []diag.Message {
	switch hexutil.Format(req) {
	case "01 00":
		return []diag.Message{msg(0x7E8, "41 00 BE 1F A8 13"), msg(0x7E9, "41 00 80 00 00 00")}
	case "01 01":
		// Engine: catalyst supported and complete. Second unit: catalyst
		// supported and NOT complete, EVAP supported and complete.
		return []diag.Message{msg(0x7E8, "41 01 00 07 01 00"), msg(0x7E9, "41 01 00 00 05 01")}
	case "04":
		return []diag.Message{msg(0x7E8, "7F 04 22"), msg(0x7E9, "7F 04 22")}
	}
	return nil
}

func TestReadinessMergesUnits(t *testing.T) {
	ctx := context.Background()
	h, err := NewHandler(ctx, &fakeChan{answer: twoUnits})
	if err != nil {
		t.Fatal(err)
	}
	_, _, mons, err := h.Readiness(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, m := range mons {
		got[m.Name.Get("en")] = m.Complete
	}
	if c, ok := got[monitorsSpark[0].Get("en")]; !ok || c {
		t.Errorf("catalyst: incomplete on the second unit must make it incomplete: %v", got)
	}
	if c, ok := got[monitorsSpark[2].Get("en")]; !ok || !c {
		t.Errorf("EVAP is supported by the second unit only and complete: %v", got)
	}
}

func TestClearRefusedIsNotTimeout(t *testing.T) {
	ctx := context.Background()
	h, err := NewHandler(ctx, &fakeChan{answer: twoUnits})
	if err != nil {
		t.Fatal(err)
	}
	err = h.ClearDTC(ctx)
	if diag.IsTimeout(err) || !diag.IsNRC(err, diag.NRCConditionsNotCorrect) {
		t.Fatalf("clearing with the engine running must report the refusal, got %v", err)
	}
}

// A car that answers 03 and 07 but not 0A keeps no permanent codes:
// it is asked once, not at every reading (each silence costs the whole
// answer wait).
func TestPermanentAskedOnce(t *testing.T) {
	ctx := context.Background()
	asked := 0
	ch := &fakeChan{answer: func(req []byte) []diag.Message {
		switch hexutil.Format(req) {
		case "0A":
			asked++
			return nil
		case "03":
			return []diag.Message{msg(0x7E8, "43 01 03 01")}
		case "07":
			return []diag.Message{msg(0x7E8, "47 00")}
		}
		return twoUnits(req)
	}}
	h, err := NewHandler(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		codes, err := h.ReadDTC(ctx)
		if err != nil || len(codes) != 1 || codes[0].Code != "P0301" {
			t.Fatalf("reading %d: %+v %v", i, codes, err)
		}
	}
	if asked != 1 {
		t.Fatalf("0A asked %d times", asked)
	}
}
