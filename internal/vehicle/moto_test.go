package vehicle

import (
	"context"
	"math"
	"testing"
	"time"
)

// TestMotorcycles connects the simulated Suzuki and Kawasaki with the
// motorcycle profile and checks that the decoded values match the
// simulated engine, and that codes are read and cleared.
func TestMotorcycles(t *testing.T) {
	cases := []struct {
		variant, def, code string
	}{
		{"moto-suzuki", "suzuki-sds", "P0351"},
		{"moto-kawasaki", "kawasaki-kds", "33"},
	}
	for _, c := range cases {
		t.Run(c.variant, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			s, err := Connect(ctx, Config{Adapter: AdapterSim, Profile: ProfileMoto, SimVariant: c.variant}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			e, err := s.ECU("")
			if err != nil {
				t.Fatal(err)
			}
			if e.Desc.Definition != c.def {
				t.Fatalf("definition %q, want %q", e.Desc.Definition, c.def)
			}
			vals, err := e.Handler().Read(ctx, []string{"rpm", "ect", "ubat"})
			if err != nil || len(vals) != 3 {
				t.Fatalf("read: %+v %v", vals, err)
			}
			st := s.World().Engine.State()
			near := func(name string, got, want, tol float64) {
				if math.Abs(got-want) > tol {
					t.Errorf("%s = %.2f, simulated %.2f", name, got, want)
				}
			}
			for _, v := range vals {
				if !v.OK {
					t.Fatalf("value %s not read: %+v", v.ID, vals)
				}
			}
			near("engine speed", vals[0].V, st.RPM*1.5, 150)
			near("coolant", vals[1].V, st.CoolantC, 1.5)
			near("battery", vals[2].V, st.BatteryV, 0.2)
			codes, err := e.Handler().ReadDTC(ctx)
			if err != nil || len(codes) == 0 || codes[0].Code != c.code || codes[0].Desc.Empty() {
				t.Fatalf("codes %+v %v", codes, err)
			}
			if err := e.Handler().ClearDTC(ctx); err != nil {
				t.Fatal(err)
			}
			if codes, err := e.Handler().ReadDTC(ctx); err != nil || len(codes) != 0 {
				t.Fatalf("after clearing: %+v %v", codes, err)
			}
		})
	}
}
