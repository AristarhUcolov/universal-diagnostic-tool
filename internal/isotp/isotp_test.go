package isotp_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/can"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/isotp"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/sim"
)

type warnings struct {
	mu   sync.Mutex
	list []string
}

func (w *warnings) Log(e journal.Entry) {
	if e.Kind == journal.Warn {
		w.mu.Lock()
		w.list = append(w.list, e.Text)
		w.mu.Unlock()
	}
}

// Two units answer a functional request with long messages; the second
// one stops after its first frame (as a gearbox unit does when the flow
// control comes too late). The first answer arrives, and the warning
// about the second tells the timing.
func TestIncompleteAnswer(t *testing.T) {
	bus := sim.NewCANBus(500000)
	defer bus.Close()
	ecu := bus.Endpoint("units")
	go func() {
		ctx := context.Background()
		for {
			f, err := ecu.Recv(ctx, 5*time.Second)
			if err != nil {
				return
			}
			switch {
			case f.ID == 0x7DF:
				ecu.Send(ctx, can.NewFrame(0x7E8, false, []byte{0x10, 0x0A, 0x41, 0x0C, 0x0A, 0x3B, 0x05, 0x71}))
				ecu.Send(ctx, can.NewFrame(0x7E9, false, []byte{0x10, 0x0B, 0x41, 0x0C, 0x0A, 0x3C, 0x05, 0x71}))
			case f.ID == 0x7E0 && f.Data[0] == 0x30:
				ecu.Send(ctx, can.NewFrame(0x7E8, false, []byte{0x21, 0x0D, 0x00, 0x42, 0x37, 0x18, 0, 0}))
			}
		}
	}()
	w := &warnings{}
	mux := can.NewMux(bus.Endpoint("tester"), nil)
	defer mux.Close()
	conn := isotp.New(mux, isotp.OBDFunctional(false), w)
	start := time.Now()
	msgs, err := diag.RequestAll(context.Background(), conn, []byte{0x01, 0x0C, 0x05, 0x0D, 0x42}, time.Second, 100*time.Millisecond)
	if err != nil || len(msgs) != 1 || msgs[0].Src != 0x7E8 || len(msgs[0].Data) != 10 {
		t.Fatalf("answers %+v, %v", msgs, err)
	}
	if d := time.Since(start); d > 800*time.Millisecond {
		t.Fatalf("the lost answer held the request up for %v", d)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.list) != 1 || !strings.Contains(w.list[0], "message from 7E9 incomplete (6 of 11 bytes") ||
		!strings.Contains(w.list[0], "flow control to 7E1") {
		t.Fatalf("warnings %q", w.list)
	}
}
