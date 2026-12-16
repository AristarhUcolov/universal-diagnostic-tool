package vehicle

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestOBDInfo: the identification of an OBD-II car includes the
// calibration verification number and the in-use monitor performance,
// on CAN and on K-Line (where the data comes in four-byte messages).
func TestOBDInfo(t *testing.T) {
	for _, variant := range []string{"can", "obd-kline"} {
		t.Run(variant, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			s, err := Connect(ctx, Config{Adapter: AdapterSim, Profile: ProfileOBD, SimVariant: variant}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			e, err := s.ECU("")
			if err != nil {
				t.Fatal(err)
			}
			items, err := e.Handler().Identify(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, it := range items {
				// Keys carry the answering unit: cvn.7E8 on CAN, cvn.10 on K-Line.
				if i := strings.IndexByte(it.Key, '.'); i > 0 {
					rest := it.Key[i+1:]
					if j := strings.IndexByte(rest, '.'); j > 0 {
						got[it.Key[:i]+"."+rest[j+1:]] = it.Value
						continue
					}
					got[it.Key[:i]] = it.Value
					continue
				}
				got[it.Key] = it.Value
			}
			for key, want := range map[string]string{
				"cvn": "1A2B3C4D", "ign": "812", "obdcond": "640",
				"iumpr.cat1": "120 / 450 = 0.27", "iumpr.evap": "80 / 450 = 0.18",
			} {
				if got[key] != want {
					t.Errorf("%s = %q, want %q", key, got[key], want)
				}
			}
			if _, ok := got["iumpr.cat2"]; ok {
				t.Error("a monitor without counts is listed")
			}
		})
	}
}
