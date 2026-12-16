package vehicle

import (
	"context"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/can"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/sim"
)

// talker sends a frame every 5 ms until the bus closes.
func talker(bus *sim.CANBus, id uint32, ext bool) {
	ep := bus.Endpoint("vehicle")
	go func() {
		for {
			if ep.Send(context.Background(), can.NewFrame(id, ext, []byte{1, 2, 3, 4, 5, 6, 7, 8})) != nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
}

// The bit rate is found by listening: a truck's J1939 broadcasts at
// 250 kbit/s are heard there, and nothing is sent at 500 kbit/s.
func TestSniffBitrate(t *testing.T) {
	truck := sim.NewCANBus(250000)
	defer truck.Close()
	talker(truck, 0x0CF00400, true) // EEC1 from the engine
	quiet := sim.NewCANBus(500000)
	defer quiet.Close()
	var tried []int
	listen := func(br int) (can.Bus, error) {
		tried = append(tried, br)
		if br == 250000 {
			return truck.Endpoint("tester"), nil
		}
		return quiet.Endpoint("tester"), nil
	}
	s := &Session{}
	step := func(string, ...any) {}
	br, j, ok := s.sniffBitrate(context.Background(), []int{500000, 250000}, listen, step)
	if !ok || br != 250000 || !j {
		t.Fatalf("got %d kbit/s, J1939 %v, ok %v (tried %v)", br/1000, j, ok, tried)
	}

	// A car's 11-bit traffic is not taken for J1939.
	car := sim.NewCANBus(500000)
	defer car.Close()
	talker(car, 0x316, false)
	br, j, ok = s.sniffBitrate(context.Background(), []int{500000, 250000},
		func(int) (can.Bus, error) { return car.Endpoint("tester"), nil }, step)
	if !ok || br != 500000 || j {
		t.Fatalf("car: got %d kbit/s, J1939 %v, ok %v", br/1000, j, ok)
	}

	// A quiet bus (a gateway that only answers) leaves the search to
	// asking; so does an adapter that cannot listen.
	if _, _, ok := s.sniffBitrate(context.Background(), []int{500000, 250000},
		func(int) (can.Bus, error) { return quiet.Endpoint("tester"), nil }, step); ok {
		t.Fatal("a quiet bus gave a bit rate")
	}
	if _, _, ok := s.sniffBitrate(context.Background(), []int{500000, 250000},
		func(int) (can.Bus, error) { return nil, can.ErrNoListen }, step); ok {
		t.Fatal("an adapter that cannot listen gave a bit rate")
	}
}
