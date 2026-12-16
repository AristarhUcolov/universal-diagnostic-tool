package sim

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/can"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/elm327"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/isotp"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j1939"
)

// ELMBackend connects the ELM327 emulator to the simulated CAN car, so
// that the real ELM327 driver can be exercised without hardware.
type ELMBackend struct {
	mu     sync.Mutex
	mux    *can.Mux
	engine *Engine
	conns  map[uint32]*isotp.Conn
}

// NewELMBackend attaches to the bus.
func NewELMBackend(bus *CANBus, e *Engine) *ELMBackend {
	return &ELMBackend{mux: can.NewMux(bus.Endpoint("elm327"), nil), engine: e, conns: map[uint32]*isotp.Conn{}}
}

func (b *ELMBackend) conn(header []byte) *isotp.Conn {
	tx := uint32(0x7DF)
	if len(header) > 0 {
		tx = 0
		for _, v := range header {
			tx = tx<<8 | uint32(v)
		}
	}
	if c, ok := b.conns[tx]; ok {
		return c
	}
	var c *isotp.Conn
	if tx == 0x7DF {
		c = isotp.New(b.mux, isotp.OBDFunctional(false), nil)
	} else {
		c = isotp.New(b.mux, isotp.DefaultConfig(tx, tx+8), nil)
	}
	b.conns[tx] = c
	return c
}

// Transact implements elm327.Backend.
func (b *ELMBackend) Transact(ctx context.Context, proto byte, header []byte, data []byte) ([]elm327.Answer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.conn(header)
	msgs, err := diag.RequestAll(ctx, c, data, 500*time.Millisecond, 80*time.Millisecond)
	if err != nil {
		return nil, err
	}
	out := make([]elm327.Answer, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, elm327.Answer{Src: m.Src, Data: m.Data})
	}
	return out, nil
}

// Protocol implements elm327.Backend.
func (b *ELMBackend) Protocol() byte { return '6' }

// bitrate is the rate of the simulated bus.
func (b *ELMBackend) bitrate() int { return b.mux.Bus().Info().Bitrate }

// Monitor implements elm327.Monitor: every frame on the simulated bus,
// when the emulated adapter listens at the bus's bit rate.
func (b *ELMBackend) Monitor(ctx context.Context, bitrate int, emit func(elm327.MonitorFrame)) {
	if bitrate != b.bitrate() {
		<-ctx.Done() // a wrong bit rate: nothing readable
		return
	}
	sub := b.mux.Subscribe(nil, 4096)
	defer sub.Close()
	for {
		f, err := sub.Recv(ctx, 200*time.Millisecond)
		if err != nil {
			if errors.Is(err, can.ErrTimeout) {
				continue
			}
			return
		}
		emit(elm327.MonitorFrame{ID: f.ID, Ext: f.Ext, Data: append([]byte(nil), f.Payload()...)})
	}
}

// elmJ1939Wait is how long the emulated adapter collects the answers to
// a J1939 request.
var elmJ1939Wait = 700 * time.Millisecond

// RequestPGN implements elm327.J1939Backend: the request goes on the bus
// from address F9, as the adapter sends it, and everything of that
// group (answers, broadcasts) is collected, the multi-packet ones put
// together (with the flow control a real adapter sends for them).
func (b *ELMBackend) RequestPGN(ctx context.Context, bitrate int, pgn uint32, dst byte) []elm327.J1939Message {
	if bitrate != b.bitrate() {
		return nil
	}
	link := j1939.NewCANLink(b.mux, j1939.AddrTool1, nil)
	defer link.Close()
	if err := link.Request(ctx, pgn, dst); err != nil {
		return nil
	}
	var out []elm327.J1939Message
	deadline := time.Now().Add(elmJ1939Wait)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return out
		}
		m, err := link.Recv(ctx, left)
		if err != nil {
			if errors.Is(err, j1939.ErrTimeout) || ctx.Err() != nil {
				return out
			}
			continue
		}
		acked := len(m.Data) >= 8 && m.PGN == j1939.PGNAck &&
			uint32(m.Data[5])|uint32(m.Data[6])<<8|uint32(m.Data[7])<<16 == pgn
		if m.PGN == pgn || acked {
			out = append(out, elm327.J1939Message{PGN: m.PGN, Priority: m.Priority, Src: m.Src, Dst: m.Dst, Data: m.Data})
		}
	}
}

// Voltage implements elm327.Backend.
func (b *ELMBackend) Voltage() float64 { return b.engine.State().BatteryV }

// ELMPort returns a port connected to an emulated ELM327 that is plugged
// into the simulated car.
func ELMPort(bus *CANBus, e *Engine) elm327.Port {
	client, server := bufferedPipe()
	em := elm327.NewEmulator(NewELMBackend(bus, e))
	em.Desc = "UDT simulated ELM327"
	go func() {
		_ = em.Serve(context.Background(), server)
		server.Close()
	}()
	return elm327.NewConnPort(client, "simulated ELM327")
}
