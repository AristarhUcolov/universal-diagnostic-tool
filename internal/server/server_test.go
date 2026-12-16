package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/settings"
)

// newTestServer starts a server on a free loopback port. The configuration
// directory points into a temporary folder so tests never touch the
// user's real settings.
func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	s, err := New(settings.Defaults(), journal.New(1000))
	if err != nil {
		t.Fatal(err)
	}
	base, err := s.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, strings.TrimSuffix(base, "/")
}

func do(t *testing.T, method, url, host, token, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	if token != "" {
		req.Header.Set("X-UDT-Token", token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func TestAccessControl(t *testing.T) {
	s, base := newTestServer(t)
	cases := []struct {
		name, path, host, token string
		want                    int
	}{
		{"health needs no token", "/api/health", "", "", http.StatusOK},
		{"api without token", "/api/status", "", "", http.StatusUnauthorized},
		{"api with a wrong token", "/api/status", "", "0123456789abcdef0123456789abcdef", http.StatusUnauthorized},
		{"api with the token", "/api/status", "", s.Token, http.StatusOK},
		{"token in the query", "/api/status?t=" + s.Token, "", "", http.StatusOK},
		{"foreign host (DNS rebinding)", "/api/health", "evil.example:80", "", http.StatusForbidden},
		{"foreign host with the token", "/api/status", "evil.example", s.Token, http.StatusForbidden},
		{"localhost name", "/api/health", "localhost:1234", "", http.StatusOK},
		{"IPv6 loopback", "/api/health", "[::1]:1234", "", http.StatusOK},
		{"network address when not shared", "/api/health", "192.168.1.20:8080", "", http.StatusForbidden},
		{"page", "/", "", "", http.StatusOK},
		{"assets", "/assets/app.css", "", "", http.StatusOK},
	}
	for _, c := range cases {
		got, _ := do(t, "GET", base+c.path, c.host, c.token, "")
		if got != c.want {
			t.Errorf("%s: status %d, want %d", c.name, got, c.want)
		}
	}
}

func TestIndexToken(t *testing.T) {
	s, base := newTestServer(t)
	// A loopback client (this program's own window) gets the token.
	code, body := do(t, "GET", base+"/", "", "", "")
	if code != http.StatusOK || !strings.Contains(body, s.Token) {
		t.Fatalf("loopback page: status %d, token present %v", code, strings.Contains(body, s.Token))
	}
	// A device on the network must not: it has to bring the token from
	// the link shown in the program.
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "192.168.1.50:51000"
	rec := httptest.NewRecorder()
	s.serveIndex(rec, req)
	if strings.Contains(rec.Body.String(), s.Token) {
		t.Fatal("page served to a network client contains the access token")
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("page has no Content-Security-Policy")
	}
}

// TestOpenURL checks that the program window can open only its own
// pages in the system browser: the URL goes to the shell, so anything
// else could start a program.
func TestOpenURL(t *testing.T) {
	s, _ := newTestServer(t)
	var opened []string
	old := openExternal
	openExternal = func(u string) error { opened = append(opened, u); return nil }
	t.Cleanup(func() { openExternal = old })
	cases := []struct {
		url, from string
		want      int
	}{
		{"https://ko-fi.com/AristarhUcolov", "127.0.0.1:50000", http.StatusOK},
		{"https://buymeacoffee.com/aristarh.ucolov", "127.0.0.1:50000", http.StatusOK},
		{"https://www.donationalerts.com/c/aristarh_ucolov", "127.0.0.1:50000", http.StatusOK},
		{"https://github.com/AristarhUcolov/universal-diagnostic-tool/issues", "127.0.0.1:50000", http.StatusOK},
		{"https://ko-fi.com/AristarhUcolov.evil.example", "127.0.0.1:50000", http.StatusForbidden},
		{"https://evil.example/", "127.0.0.1:50000", http.StatusForbidden},
		{"file:///C:/Windows/System32/calc.exe", "127.0.0.1:50000", http.StatusForbidden},
		{"https://github.com/AristarhUcolov/universal-diagnostic-tool/\" & calc", "127.0.0.1:50000", http.StatusForbidden},
		{"https://ko-fi.com/AristarhUcolov", "192.168.1.50:50000", http.StatusForbidden},
	}
	for _, c := range cases {
		body, _ := json.Marshal(map[string]string{"url": c.url})
		req := httptest.NewRequest("POST", "/api/open-url", strings.NewReader(string(body)))
		req.RemoteAddr = c.from
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.apiOpenURL(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s from %s: status %d, want %d", c.url, c.from, rec.Code, c.want)
		}
	}
	if len(opened) != 4 {
		t.Errorf("opened %v, want the 4 allowed links", opened)
	}
}

// TestServiceEndpoints covers the service page and the repair advice:
// an output test refused with a reason code, the restart and the advice
// attached to trouble codes.
func TestServiceEndpoints(t *testing.T) {
	s, base := newTestServer(t)
	tok := s.Token
	if code, body := do(t, "POST", base+"/api/connect", "", tok, `{"adapter":"sim","profile":"ru-kwp","simVariant":"vaz-m154"}`); code != http.StatusOK {
		t.Fatalf("connect: %d %s", code, body)
	}
	deadline := time.Now().Add(40 * time.Second)
	for {
		_, body := do(t, "GET", base+"/api/status", "", tok, "")
		if strings.Contains(body, `"state":"connected"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not connected: %s", body)
		}
		time.Sleep(200 * time.Millisecond)
	}

	code, body := do(t, "GET", base+"/api/repair", "", tok, "")
	var rep struct {
		Hints []struct {
			ID string `json:"id"`
		} `json:"hints"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &rep) != nil || len(rep.Hints) < 20 {
		t.Fatalf("repair advice: %d, %d hints", code, len(rep.Hints))
	}

	code, body = do(t, "GET", base+"/api/ecu/e1/dtc", "", tok, "")
	var codes struct {
		Codes []struct {
			Code string `json:"code"`
			Hint string `json:"hint"`
		} `json:"codes"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &codes) != nil || len(codes.Codes) == 0 {
		t.Fatalf("dtc: %d %s", code, body)
	}
	for _, c := range codes.Codes {
		if c.Hint == "" {
			t.Errorf("%s has no repair advice", c.Code)
		}
	}

	// The simulated engine runs: an injector pulse must be refused with
	// a code the interface can explain.
	code, body = do(t, "POST", base+"/api/ecu/e1/actuate", "", tok, `{"id":"inj1","action":"pulse"}`)
	if code != http.StatusConflict || !strings.Contains(body, `"code":"engine_off"`) {
		t.Fatalf("injector pulse with the engine running: %d %s", code, body)
	}

	if code, body := do(t, "POST", base+"/api/ecu/e1/reset", "", tok, `{}`); code != http.StatusOK {
		t.Fatalf("reset: %d %s", code, body)
	}
	if code, body := do(t, "GET", base+"/api/ecu/e1/dtc", "", tok, ""); code != http.StatusOK {
		t.Fatalf("dtc after the restart: %d %s", code, body)
	}
}

// TestTryAndUpdates covers the parts of the interface for first steps:
// trying the simulator keeps the user's own last connection, the update
// check stays off the network when it is switched off, and the status
// tells about a running recording.
func TestTryAndUpdates(t *testing.T) {
	s, base := newTestServer(t)
	tok := s.Token
	s.settings.Last.Adapter, s.settings.Last.Port = "kkl", "COM3"
	s.settings.Updates = false
	s.updates.API = "http://127.0.0.1:1/releases/latest" // nothing listens there

	var u struct {
		Current   string `json:"current"`
		Available bool   `json:"available"`
		Error     string `json:"error"`
	}
	code, body := do(t, "GET", base+"/api/update", "", tok, "")
	if code != http.StatusOK || json.Unmarshal([]byte(body), &u) != nil || u.Current == "" || u.Error != "" || u.Available {
		t.Fatalf("update check switched off: %d %s", code, body)
	}
	// The button in the settings asks even then, and a failure is told,
	// not hidden behind "no update".
	code, body = do(t, "GET", base+"/api/update?force=1", "", tok, "")
	if code != http.StatusOK || json.Unmarshal([]byte(body), &u) != nil || u.Error == "" || u.Available {
		t.Fatalf("forced check without a server: %d %s", code, body)
	}

	if code, body := do(t, "POST", base+"/api/connect?try=1", "", tok, `{"adapter":"sim","profile":"auto","simVariant":"can"}`); code != http.StatusOK {
		t.Fatalf("try the simulator: %d %s", code, body)
	}
	if s.settings.Last.Adapter != "kkl" || s.settings.Last.Port != "COM3" {
		t.Fatalf("trying the simulator replaced the last connection: %+v", s.settings.Last)
	}
	deadline := time.Now().Add(40 * time.Second)
	for {
		_, body := do(t, "GET", base+"/api/status", "", tok, "")
		if strings.Contains(body, `"state":"connected"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not connected: %s", body)
		}
		time.Sleep(200 * time.Millisecond)
	}

	if code, body := do(t, "POST", base+"/api/record/start", "", tok, `{}`); code != http.StatusOK {
		t.Fatalf("record: %d %s", code, body)
	}
	if _, body := do(t, "GET", base+"/api/status", "", tok, ""); !strings.Contains(body, `"recording":`) {
		t.Fatalf("status during a recording: %s", body)
	}
	if code, body := do(t, "POST", base+"/api/record/stop", "", tok, `{}`); code != http.StatusOK || !strings.Contains(body, ".csv") {
		t.Fatalf("stop recording: %d %s", code, body)
	}
	if _, body := do(t, "GET", base+"/api/status", "", tok, ""); strings.Contains(body, `"recording":`) {
		t.Fatalf("status after the recording: %s", body)
	}
}

// connectTo connects the test server to a simulated vehicle (request is
// the body of /api/connect) and returns the id of the first control unit.
func connectTo(t *testing.T, base, tok, request string) string {
	t.Helper()
	if code, body := do(t, "POST", base+"/api/connect", "", tok, request); code != http.StatusOK {
		t.Fatalf("connect: %d %s", code, body)
	}
	var status struct {
		State string `json:"state"`
		Error string `json:"error"`
		ECUs  []struct {
			ID string `json:"id"`
		} `json:"ecus"`
	}
	deadline := time.Now().Add(40 * time.Second)
	for {
		_, body := do(t, "GET", base+"/api/status", "", tok, "")
		if err := json.Unmarshal([]byte(body), &status); err != nil {
			t.Fatal(err)
		}
		if status.State == "connected" || status.State == "error" || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if status.State != "connected" || len(status.ECUs) == 0 {
		t.Fatalf("state %q (%s), %d control units", status.State, status.Error, len(status.ECUs))
	}
	return status.ECUs[0].ID
}

// TestReport: the report of an OBD-II car names the vehicle from its VIN,
// sums up the codes and the warning lamp, and is in the language asked.
func TestReport(t *testing.T) {
	s, base := newTestServer(t)
	tok := s.Token
	connectTo(t, base, tok, `{"adapter":"sim","profile":"obd","simVariant":"can"}`)
	code, body := do(t, "GET", base+"/api/report?lang=ru&t="+tok, "", "", "")
	if code != http.StatusOK {
		t.Fatalf("report: %d %s", code, body)
	}
	for _, want := range []string{"XTH31100041234567", "GAZ", "2004", "Итог", "Лампа неисправности (MIL)", "Стоп-кадр", "Мониторы готовности"} {
		if !strings.Contains(body, want) {
			t.Errorf("the report has no %q", want)
		}
	}
	if code, body := do(t, "POST", base+"/api/disconnect", "", tok, `{}`); code != http.StatusOK {
		t.Fatalf("disconnect: %d %s", code, body)
	}
}

// TestScanEndpoint: the system scan adds the ABS and airbag units of the
// simulated CAN car; a K-Line car has no scan.
func TestScanEndpoint(t *testing.T) {
	s, base := newTestServer(t)
	tok := s.Token
	connectTo(t, base, tok, `{"adapter":"sim","profile":"obd","simVariant":"can"}`)
	code, body := do(t, "POST", base+"/api/scan", "", tok, `{}`)
	var scan struct {
		Units []struct {
			Tx  string `json:"tx"`
			New bool   `json:"new"`
			ECU string `json:"ecu"`
		} `json:"units"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &scan) != nil {
		t.Fatalf("scan: %d %s", code, body)
	}
	added := 0
	for _, u := range scan.Units {
		if u.New {
			added++
		}
	}
	if added != 3 {
		t.Errorf("scan added %d units, want 3 (engine UDS, ABS, airbag): %s", added, body)
	}
	_, body = do(t, "GET", base+"/api/status", "", tok, "")
	var status struct {
		ECUs []struct {
			Desc struct {
				Role map[string]string `json:"role"`
			} `json:"desc"`
		} `json:"ecus"`
		Scan any `json:"scan"`
	}
	if err := json.Unmarshal([]byte(body), &status); err != nil {
		t.Fatal(err)
	}
	if len(status.ECUs) != 4 || status.ECUs[2].Desc.Role["ru"] == "" || status.Scan != nil {
		t.Errorf("status after the scan: %s", body)
	}
	do(t, "POST", base+"/api/disconnect", "", tok, `{}`)

	s2, base2 := newTestServer(t)
	connectTo(t, base2, s2.Token, `{"adapter":"sim","profile":"obd","simVariant":"obd-kline"}`)
	if code, body := do(t, "POST", base2+"/api/scan", "", s2.Token, `{}`); code != http.StatusConflict || !strings.Contains(body, "scan_nocan") {
		t.Errorf("scan on K-Line: %d %s", code, body)
	}
	do(t, "POST", base2+"/api/disconnect", "", s2.Token, `{}`)
}

// TestVINEndpoint decodes a number and refuses empty or oversized ones.
func TestVINEndpoint(t *testing.T) {
	s, base := newTestServer(t)
	tok := s.Token
	code, body := do(t, "GET", base+"/api/vin?v=1HGCM82633A004352", "", tok, "")
	var info struct {
		Valid     bool   `json:"valid"`
		Check     string `json:"check"`
		ModelYear int    `json:"modelYear"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &info) != nil {
		t.Fatalf("vin: %d %s", code, body)
	}
	if !info.Valid || info.Check != "valid" || info.ModelYear != 2003 {
		t.Errorf("decoded %+v", info)
	}
	for _, q := range []string{"", strings.Repeat("A", 65)} {
		if code, _ := do(t, "GET", base+"/api/vin?v="+q, "", tok, ""); code != http.StatusBadRequest {
			t.Errorf("vin %q: status %d, want 400", q, code)
		}
	}
}

// TestAnalyzeEndpoint asks what codes point to together.
func TestAnalyzeEndpoint(t *testing.T) {
	s, base := newTestServer(t)
	tok := s.Token
	var r struct {
		Findings []struct {
			ID    string   `json:"id"`
			Codes []string `json:"codes"`
		} `json:"findings"`
	}
	code, body := do(t, "GET", base+"/api/analyze?codes=p0174,%20P0171,U0100%3BU0121", "", tok, "")
	if code != http.StatusOK || json.Unmarshal([]byte(body), &r) != nil {
		t.Fatalf("analyze: %d %s", code, body)
	}
	var ids []string
	for _, f := range r.Findings {
		ids = append(ids, f.ID)
	}
	if got := strings.Join(ids, ","); got != "lean-both,network" {
		t.Errorf("findings %s, want lean-both,network", got)
	}
	if len(r.Findings) > 0 && strings.Join(r.Findings[0].Codes, ",") != "P0171,P0174" {
		t.Errorf("lean-both codes %v", r.Findings[0].Codes)
	}
	// No codes, or codes that point nowhere together: an empty list, not null.
	for _, q := range []string{"", "P0134"} {
		if code, body := do(t, "GET", base+"/api/analyze?codes="+q, "", tok, ""); code != http.StatusOK || !strings.Contains(body, `"findings":[]`) {
			t.Errorf("analyze %q: %d %s", q, code, body)
		}
	}
	if code, _ := do(t, "GET", base+"/api/analyze?codes="+strings.Repeat("P0300,", 700), "", tok, ""); code != http.StatusBadRequest {
		t.Errorf("a very long list: status %d, want 400", code)
	}
}

// TestSimulatedSession drives the API like the interface does: connect to
// the simulated GAZ-3110 (Микас-7.1), read the trouble codes, poll values
// and build the report.
func TestSimulatedSession(t *testing.T) {
	s, base := newTestServer(t)
	tok := s.Token
	id := connectTo(t, base, tok, `{"adapter":"sim","profile":"ru-auto","simVariant":"gaz-mikas"}`)

	code, body := do(t, "GET", base+"/api/ecu/"+id+"/dtc", "", tok, "")
	if code != http.StatusOK {
		t.Fatalf("dtc: %d %s", code, body)
	}
	var codes struct {
		Codes []struct {
			Code  string `json:"code"`
			Known bool   `json:"known"`
		} `json:"codes"`
	}
	if err := json.Unmarshal([]byte(body), &codes); err != nil {
		t.Fatal(err)
	}
	if len(codes.Codes) == 0 {
		t.Fatalf("the simulated car stores trouble codes, got none: %s", body)
	}
	if !strings.Contains(body, `"findings":[`) {
		t.Errorf("the codes come without the findings list: %s", body)
	}
	for _, c := range codes.Codes {
		if !c.Known {
			t.Errorf("code %s has no description", c.Code)
		}
	}

	code, body = do(t, "POST", base+"/api/ecu/"+id+"/read", "", tok, `{"ids":["freq","twat"]}`)
	var read struct {
		Values []struct {
			ID string  `json:"id"`
			V  float64 `json:"v"`
			OK bool    `json:"ok"`
		} `json:"values"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &read) != nil || len(read.Values) != 2 {
		t.Fatalf("read: %d %s", code, body)
	}
	for _, v := range read.Values {
		if !v.OK {
			t.Errorf("value %s not read", v.ID)
		}
	}
	if rpm := read.Values[0].V; rpm < 500 || rpm > 7000 {
		t.Errorf("engine speed %v rpm is not plausible for a running engine", rpm)
	}

	code, body = do(t, "GET", base+"/api/report?t="+tok, "", "", "")
	if code != http.StatusOK || !strings.Contains(body, codes.Codes[0].Code) {
		t.Fatalf("report: status %d, contains %s: %v", code, codes.Codes[0].Code, strings.Contains(body, codes.Codes[0].Code))
	}

	if code, body := do(t, "POST", base+"/api/disconnect", "", tok, `{}`); code != http.StatusOK {
		t.Fatalf("disconnect: %d %s", code, body)
	}
}

// When the interface is shared on the network, phones use the
// computer's address, but a domain name (DNS rebinding) is still refused.
func TestAllowedHostLAN(t *testing.T) {
	for host, want := range map[string]bool{
		"192.168.1.20:8080": true, "10.0.0.5": true, "[fe80::1]:8080": true, "localhost:8080": true,
		"127.0.0.1:8080": true, "evil.example:8080": false, "192.168.1.20.nip.io:8080": false, "": false,
	} {
		if got := allowedHost(host, true); got != want {
			t.Errorf("allowedHost(%q, lan) = %v, want %v", host, got, want)
		}
	}
}

// garageList waits for the history to show n vehicles (it is written
// after the answer to the interface).
func garageList(t *testing.T, base, tok string, n int) (string, []map[string]any) {
	t.Helper()
	var g struct {
		Current  string           `json:"current"`
		Vehicles []map[string]any `json:"vehicles"`
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		code, body := do(t, "GET", base+"/api/garage", "", tok, "")
		if code != http.StatusOK || json.Unmarshal([]byte(body), &g) != nil {
			t.Fatalf("garage: %d %s", code, body)
		}
		if len(g.Vehicles) >= n || time.Now().After(deadline) {
			return g.Current, g.Vehicles
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestGarage reads and clears codes and finds them in the history: a car
// known by its VIN and a Микас without one.
func TestGarage(t *testing.T) {
	s, base := newTestServer(t)
	s.gst.sim.Store(true)
	tok := s.Token
	id := connectTo(t, base, tok, `{"adapter":"sim","profile":"obd","simVariant":"can"}`)
	if code, body := do(t, "GET", base+"/api/ecu/"+id+"/dtc", "", tok, ""); code != http.StatusOK {
		t.Fatalf("dtc: %d %s", code, body)
	}
	current, list := garageList(t, base, tok, 1)
	const car = "vin-XTH31100041234567"
	if len(list) != 1 || list[0]["id"] != car || current != car {
		t.Fatalf("current %q, vehicles %v", current, list)
	}
	if title, _ := list[0]["title"].(map[string]any); title == nil || !strings.Contains(fmt.Sprint(title["en"]), "2004") {
		t.Errorf("title %v", list[0]["title"])
	}
	if codes := fmt.Sprint(list[0]["codes"]); !strings.Contains(codes, "P0443") {
		t.Errorf("codes of the last visit: %s", codes)
	}

	if code, body := do(t, "POST", base+"/api/ecu/"+id+"/dtc/clear", "", tok, ""); code != http.StatusOK {
		t.Fatalf("clear: %d %s", code, body)
	}
	var v struct {
		Visits []struct {
			Units []struct {
				Found   []struct{ Code string } `json:"found"`
				Cleared time.Time               `json:"cleared"`
			} `json:"units"`
		} `json:"visits"`
		Name string `json:"name"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		code, body := do(t, "GET", base+"/api/garage/"+car, "", tok, "")
		if code != http.StatusOK || json.Unmarshal([]byte(body), &v) != nil {
			t.Fatalf("vehicle: %d %s", code, body)
		}
		if len(v.Visits) == 1 && len(v.Visits[0].Units) == 1 && !v.Visits[0].Units[0].Cleared.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the clearing is not in the history: %s", body)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(v.Visits[0].Units[0].Found) < 2 {
		t.Errorf("found before clearing: %+v", v.Visits[0].Units[0].Found)
	}

	if code, body := do(t, "PATCH", base+"/api/garage/"+car, "", tok, `{"name":"Волга"}`); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, body)
	}
	if _, list = garageList(t, base, tok, 1); list[0]["name"] != "Волга" {
		t.Errorf("name %v", list[0]["name"])
	}

	// A Микас tells no VIN: it is known by itself.
	mikas := connectTo(t, base, tok, `{"adapter":"sim","profile":"ru-auto","simVariant":"gaz-mikas"}`)
	if code, body := do(t, "GET", base+"/api/ecu/"+mikas+"/dtc", "", tok, ""); code != http.StatusOK {
		t.Fatalf("dtc: %d %s", code, body)
	}
	current, list = garageList(t, base, tok, 2)
	if len(list) != 2 || !strings.HasPrefix(current, "ecu-") || list[0]["id"] != current {
		t.Fatalf("current %q, vehicles %v", current, list)
	}

	if code, _ := do(t, "DELETE", base+"/api/garage/"+car, "", tok, ""); code != http.StatusOK {
		t.Errorf("delete: %d", code)
	}
	if code, _ := do(t, "GET", base+"/api/garage/"+car, "", tok, ""); code != http.StatusNotFound {
		t.Errorf("deleted vehicle: %d", code)
	}
	if code, _ := do(t, "DELETE", base+"/api/garage/vin-NOSUCH", "", tok, ""); code != http.StatusNotFound {
		t.Errorf("delete unknown: %d", code)
	}
}

// TestRawHonda: the terminal names the answers of a Honda motorcycle in
// both languages instead of KWP2000 service names (74 would read as
// "request download"), and refuses requests that write or unlock.
func TestRawHonda(t *testing.T) {
	s, base := newTestServer(t)
	tok := s.Token
	id := connectTo(t, base, tok, `{"adapter":"sim","profile":"moto","simVariant":"moto-honda"}`)
	code, body := do(t, "POST", base+"/api/ecu/"+id+"/raw", "", tok, `{"hex":"74 01"}`)
	if code != http.StatusOK {
		t.Fatalf("raw: %d %s", code, body)
	}
	var out struct {
		Service string `json:"service"`
		Answers []struct {
			Hex  string            `json:"hex"`
			Text map[string]string `json:"text"`
		} `json:"answers"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if out.Service != "" || len(out.Answers) != 1 || out.Error != "" ||
		out.Answers[0].Text["en"] != "faults present now, page 1: 7-2" || !strings.Contains(out.Answers[0].Text["ru"], "7-2") {
		t.Fatalf("answer: %s", body)
	}
	for _, req := range []string{"27 01", "7D 00", "00 F1"} {
		_, body := do(t, "POST", base+"/api/ecu/"+id+"/raw", "", tok, `{"hex":"`+req+`"}`)
		if !strings.Contains(body, "does not send") || strings.Contains(body, `"answers"`) {
			t.Errorf("%s: %s", req, body)
		}
	}
	if code, body := do(t, "POST", base+"/api/disconnect", "", tok, `{}`); code != http.StatusOK {
		t.Fatalf("disconnect: %d %s", code, body)
	}
}

// TestHealth: CI reads "definitionErrors": null from /api/health to see
// that every built-in description loads. The address needs no token, so
// it must not carry the error messages, which name files on the computer.
func TestHealth(t *testing.T) {
	_, base := newTestServer(t)
	code, body := do(t, "GET", base+"/api/health", "", "", "")
	var h map[string]any
	if code != http.StatusOK || json.Unmarshal([]byte(body), &h) != nil {
		t.Fatalf("health: %d %s", code, body)
	}
	if v, ok := h["definitionErrors"]; !ok || v != nil {
		t.Fatalf("definitionErrors missing or not null: %s", body)
	}
	if !strings.Contains(body, `"definitionErrors":null`) {
		t.Fatalf("the CI check would not find definitionErrors: %s", body)
	}
}
