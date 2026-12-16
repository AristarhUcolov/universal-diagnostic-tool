package server

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// TestDTCDetail reads the snapshots and extended data that UDS units of
// the simulator stored with their codes. The engine snapshot holds an
// identifier whose length only a reading of it tells (DD01).
func TestDTCDetail(t *testing.T) {
	s, base := newTestServer(t)
	tok := s.Token
	obdID := connectTo(t, base, tok, `{"adapter":"sim","profile":"obd","simVariant":"can"}`)
	if code, body := do(t, "POST", base+"/api/scan", "", tok, `{}`); code != http.StatusOK {
		t.Fatalf("scan: %d %s", code, body)
	}
	_, body := do(t, "GET", base+"/api/status", "", tok, "")
	var status struct {
		ECUs []struct {
			ID   string `json:"id"`
			Desc struct {
				Name string   `json:"name"`
				Caps []string `json:"capabilities"`
			} `json:"desc"`
		} `json:"ecus"`
	}
	if err := json.Unmarshal([]byte(body), &status); err != nil {
		t.Fatal(err)
	}
	units := map[string]string{} // name -> id of the units that keep snapshots
	for _, e := range status.ECUs {
		if slices.Contains(e.Desc.Caps, "dtcdetail") {
			units[e.Desc.Name] = e.ID
		}
	}
	if len(units) != 3 {
		t.Fatalf("units with snapshots: %v", units)
	}

	type item struct {
		DID   string `json:"did"`
		Value struct {
			V    float64 `json:"v"`
			Text string  `json:"t"`
			OK   bool    `json:"ok"`
		} `json:"value"`
		Unit string `json:"unit"`
	}
	type answer struct {
		Supported bool `json:"supported"`
		Detail    struct {
			Code      string `json:"code"`
			Snapshots []struct {
				Record int    `json:"record"`
				Items  []item `json:"items"`
				Rest   string `json:"rest"`
			} `json:"snapshots"`
			Extended string `json:"extended"`
		} `json:"detail"`
	}
	detail := func(id, code string) answer {
		t.Helper()
		c, body := do(t, "GET", base+"/api/ecu/"+id+"/dtc/detail?code="+code, "", tok, "")
		var a answer
		if c != http.StatusOK || json.Unmarshal([]byte(body), &a) != nil {
			t.Fatalf("detail %s %s: %d %s", id, code, c, body)
		}
		return a
	}
	firstRaw := func(id string) string {
		t.Helper()
		c, body := do(t, "GET", base+"/api/ecu/"+id+"/dtc", "", tok, "")
		var r struct {
			Codes []struct {
				Raw string `json:"raw"`
			} `json:"codes"`
		}
		if c != http.StatusOK || json.Unmarshal([]byte(body), &r) != nil || len(r.Codes) == 0 {
			t.Fatalf("dtc %s: %d %s", id, c, body)
		}
		return strings.Fields(r.Codes[0].Raw)[0]
	}
	values := func(items []item) map[string]item {
		m := map[string]item{}
		for _, it := range items {
			m[it.DID] = it
		}
		return m
	}

	engine := units["SIM ENGINE 1.6"]
	a := detail(engine, firstRaw(engine))
	if !a.Supported || len(a.Detail.Snapshots) != 1 || a.Detail.Snapshots[0].Rest != "" {
		t.Fatalf("engine: %+v", a)
	}
	v := values(a.Detail.Snapshots[0].Items)
	if v["F40C"].Value.V != 2240 || v["F405"].Value.V != 87 || v["F442"].Value.V != 13.9 || v["F442"].Unit != "V" {
		t.Errorf("engine values: %+v", v)
	}
	if v["DD01"].Value.Text != "00 01 86 A0" {
		t.Errorf("unknown identifier: %+v", v["DD01"])
	}
	if a.Detail.Extended != "01 03 02 28" {
		t.Errorf("extended data %q", a.Detail.Extended)
	}

	abs := units["ABS-ESP SIM8"]
	a = detail(abs, firstRaw(abs))
	if a.Detail.Code != "C0031" || len(a.Detail.Snapshots) != 1 || a.Detail.Extended != "01 02" {
		t.Fatalf("ABS: %+v", a)
	}
	if v = values(a.Detail.Snapshots[0].Items); v["F40D"].Value.V != 54 || v["F442"].Value.V != 14.1 {
		t.Errorf("ABS values: %+v", v)
	}

	// A code the unit does not keep: no snapshots, no error.
	if a = detail(abs, "400099"); len(a.Detail.Snapshots) != 0 || a.Detail.Extended != "" {
		t.Errorf("unknown code: %+v", a)
	}
	if c, body := do(t, "GET", base+"/api/ecu/"+abs+"/dtc/detail?code=P0300", "", tok, ""); c != http.StatusBadRequest {
		t.Errorf("bad code: %d %s", c, body)
	}
	// The OBD-II view of the engine has its freeze frame instead.
	if a = detail(obdID, "030000"); a.Supported {
		t.Errorf("OBD-II: %+v", a)
	}
}
