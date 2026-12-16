package vehicle

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ble"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/can"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/diag"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/doip"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/elm327"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/honda"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/iso9141"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/isotp"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j1587"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j1939"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j2534"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/kline"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/kvaser"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/kw1281"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/kwp2000"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/legacy"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/obd"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/pcan"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/rp1210"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/serial"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/sim"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/slcan"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/socketcan"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/tp20"
)

// Progress receives human-readable steps while connecting.
type Progress func(step string)

// ErrNoCANFD: the adapter cannot send CAN FD frames.
var ErrNoCANFD = errors.New("this adapter has no CAN FD: use a PCAN-USB FD, a SocketCAN FD interface or a CANable 2.0, or switch CAN FD off")

// dataBitrate is the CAN FD data phase bit rate asked for.
func (c Config) dataBitrate() int {
	if c.DataBitrate > 0 {
		return c.DataBitrate
	}
	return 2000000
}

// Connect opens the adapter and finds the control units.
func Connect(ctx context.Context, cfg Config, log journal.Logger, progress Progress) (*Session, error) {
	if cfg.Profile == "" {
		cfg.Profile = ProfileAuto
	}
	if cfg.CANFD {
		switch cfg.Adapter {
		case AdapterSim, AdapterSLCAN, AdapterSocketCAN, AdapterPCAN:
		default:
			return nil, ErrNoCANFD
		}
	}
	if progress == nil {
		progress = func(string) {}
	}
	s := &Session{Config: cfg, Started: time.Now(), log: journal.Or(log)}
	step := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		journal.Infof(s.log, "app", "%s", msg)
		progress(msg)
	}
	var err error
	switch cfg.Adapter {
	case AdapterSim:
		err = s.connectSim(ctx, step)
	case AdapterKKL:
		err = s.connectKKL(ctx, step)
	case AdapterELM, AdapterELMWiFi, AdapterELMBLE:
		err = s.connectELM(ctx, step)
	case AdapterJ2534:
		err = s.connectJ2534(ctx, step)
	case AdapterSLCAN, AdapterSocketCAN, AdapterPCAN, AdapterKvaser:
		err = s.connectCAN(ctx, step, nil)
	case AdapterRP1210:
		err = s.connectRP1210(ctx, step)
	case AdapterDoIP:
		err = s.connectDoIP(ctx, step)
	case AdapterHSFZ:
		err = s.connectHSFZ(ctx, step)
	default:
		err = fmt.Errorf("unknown adapter %q", cfg.Adapter)
	}
	if err == nil && len(s.ECUs()) == 0 && cfg.Profile != ProfileMonitor {
		err = errors.New("no control unit answered")
	}
	if err != nil {
		s.Close()
		journal.Errorf(s.log, "app", "connection failed: %v", err)
		return nil, err
	}
	s.Touch()
	s.startKeepAlive()
	step("connected: %d control unit(s)", len(s.ECUs()))
	return s, nil
}

type stepFunc func(format string, args ...any)

// hexValue parses a hex string with a default.
func hexValue(s string, def uint32) uint32 {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X"))
	if s == "" {
		return def
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return def
	}
	return uint32(v)
}

// attempt runs connection strategies until one finds a control unit.
func attempt(ctx context.Context, tries []func() error) error {
	var errs []string
	for _, t := range tries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := t(); err == nil {
			return nil
		} else {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) == 0 {
		return errors.New("this profile is not supported by the selected adapter")
	}
	return fmt.Errorf("no answer: %s", strings.Join(errs, "; "))
}

func (s *Session) definition(id string) *ecu.Definition {
	if id == "" {
		return nil
	}
	d, _ := ecu.Builtin().Get(id)
	return d
}

// ---------- K-Line ----------

func (s *Session) connectKKL(ctx context.Context, step stepFunc) error {
	opt := kline.DefaultOptions()
	switch s.Config.Echo {
	case "on":
		opt.Echo = kline.EchoOn
	case "off":
		opt.Echo = kline.EchoOff
	}
	if s.Config.DTR != nil {
		opt.DTR = *s.Config.DTR
	}
	if s.Config.RTS != nil {
		opt.RTS = *s.Config.RTS
	}
	if s.Config.InitMode == "baud360" {
		opt.Init = kline.InitBaud360
	}
	step("opening K-Line cable on %s", s.Config.Port)
	line, err := kline.OpenSerial(s.Config.Port, opt, s.log)
	if err != nil {
		return err
	}
	s.closers = append(s.closers, line)
	s.Adapter = "K-Line cable on " + s.Config.Port
	return s.klineProfiles(ctx, line, step)
}

func (s *Session) klineProfiles(ctx context.Context, line kline.Line, step stepFunc) error {
	cfg := s.Config
	ruKWP := func() error { return s.tryKWP(ctx, line, step, byte(hexValue(cfg.Address, 0x10)), "ru-kwp") }
	customKWP := func() error { return s.tryKWP(ctx, line, step, byte(hexValue(cfg.Address, 0x10)), "") }
	legacyTry := func() error { return s.tryLegacy(ctx, line, step) }
	obdTry := func() error { return s.tryOBDKLine(ctx, line, step) }
	vag := func() error { return s.tryKW1281(ctx, line, step, byte(hexValue(cfg.Address, 0x01))) }
	// after waits W5 (300 ms of idle line) before trying again: a
	// control unit only notices a new wake-up after a quiet bus.
	after := func(f func() error) func() error {
		return func() error {
			if err := sleepCtx(ctx, 300*time.Millisecond); err != nil {
				return err
			}
			return f()
		}
	}
	moto := func(addr byte) func() error { return func() error { return s.tryKWP(ctx, line, step, addr, "moto") } }
	hondaTry := func() error { return s.tryHonda(ctx, line, step) }
	var tries []func() error
	switch cfg.Profile {
	case ProfileRuKWP:
		tries = []func() error{ruKWP}
	case ProfileRuLegacy:
		tries = []func() error{legacyTry}
	case ProfileRuAuto:
		tries = []func() error{ruKWP, legacyTry, obdTry}
	case ProfileOBD:
		tries = []func() error{obdTry}
	case ProfileVAG:
		tries = []func() error{vag}
	case ProfileKWP:
		tries = []func() error{customKWP}
	case ProfileAuto:
		tries = []func() error{obdTry, ruKWP, legacyTry, vag}
	case ProfileMoto:
		// Suzuki (0x12), then Kawasaki (0x11), then Honda (its own
		// protocol), then OBD (Euro 4/5 bikes on the K-Line); an address
		// typed by the user is tried alone.
		if cfg.Address != "" {
			tries = []func() error{moto(byte(hexValue(cfg.Address, 0x12)))}
		} else {
			tries = []func() error{moto(0x12), after(moto(0x11)), after(hondaTry), after(obdTry)}
		}
	}
	return attempt(ctx, tries)
}

// tryHonda wakes up a Honda PGM-FI control unit (motorcycles of about
// 2001-2020) with its own 70 ms pulse and protocol.
func (s *Session) tryHonda(ctx context.Context, line kline.Line, step stepFunc) error {
	step("Honda PGM-FI (Honda K-Line protocol, 70 ms wake-up)")
	link, err := honda.Open(ctx, line, s.log)
	if err != nil {
		return err
	}
	h, err := honda.NewHandler(ctx, link)
	if err != nil {
		link.Close()
		return err
	}
	s.addECU(h)
	return nil
}

func (s *Session) tryKWP(ctx context.Context, line kline.Line, step stepFunc, addr byte, profile string) error {
	init := kwp2000.InitFast
	if s.Config.Init == "slow" {
		init = kwp2000.InitSlow
	}
	step("KWP2000 %s, address 0x%02X", init, addr)
	p3 := 55 * time.Millisecond
	if profile == "ru-kwp" {
		p3 = 100 * time.Millisecond
	}
	link, err := kwp2000.Open(ctx, line, kwp2000.Config{Target: addr, Tester: 0xF1, Init: init, StartComm: true, P3Min: p3}, s.log)
	if err != nil {
		return err
	}
	def := s.definition(s.Config.ECU)
	if def == nil {
		step("identifying the control unit")
		def = ecu.Builtin().MatchKWP(ctx, link, "kwp2000", profile, int(addr), s.log)
	}
	if def != nil && def.Link.P3MinMs > 0 {
		link.SetP3Min(time.Duration(def.Link.P3MinMs) * time.Millisecond)
	}
	s.addDef(ctx, ecu.NewDefHandler(link, def, "kwp2000", fmt.Sprintf("KWP2000 control unit 0x%02X", addr)))
	return nil
}

func (s *Session) tryLegacy(ctx context.Context, line kline.Line, step stepFunc) error {
	step("Микас / Январь-4 protocol, 9600 baud")
	link, err := legacy.Open(line, 9600, s.log)
	if err != nil {
		return err
	}
	var v byte
	for i := 0; i < 2; i++ {
		if v, err = link.Version(ctx); err == nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("legacy protocol: %w", err)
	}
	def := s.definition(s.Config.ECU)
	if def == nil {
		def = ecu.Builtin().MatchLegacy(v)
	}
	lh := ecu.NewLegacyHandler(link, def, v, line.Name())
	lh.Log = s.log
	s.addECU(lh)
	return nil
}

func (s *Session) tryOBDKLine(ctx context.Context, line kline.Line, step stepFunc) error {
	step("OBD-II on ISO 14230-4 (KWP2000 fast init)")
	link, err := kwp2000.Open(ctx, line, kwp2000.Config{Target: 0x33, Tester: 0xF1, Functional: true, Init: kwp2000.InitFast, StartComm: true}, s.log)
	if err == nil {
		h, herr := obd.NewHandler(ctx, link)
		if herr == nil {
			s.addECU(h)
			return nil
		}
		link.Close()
		err = herr
	}
	// ISO 9141-2: the line must be idle for W5 (300 ms) before the
	// 5-baud address.
	if err := sleepCtx(ctx, 300*time.Millisecond); err != nil {
		return err
	}
	step("OBD-II on ISO 9141-2 (5-baud init)")
	link2, err2 := iso9141.Open(ctx, line, s.log)
	if err2 == nil {
		h, herr := obd.NewHandler(ctx, link2)
		if herr == nil {
			s.addECU(h)
			return nil
		}
		link2.Close()
		err2 = herr
	}
	return fmt.Errorf("OBD-II: ISO 14230: %v; ISO 9141: %v", err, err2)
}

// bluetoothPort tells whether a serial port is a Bluetooth link.
func bluetoothPort(name string) bool {
	if strings.HasPrefix(name, "/dev/rfcomm") {
		return true
	}
	ports, _ := serial.List()
	for _, p := range ports {
		if p.Name == name {
			return p.Chip == "Bluetooth SPP" || strings.Contains(strings.ToLower(p.Description), "bluetooth")
		}
	}
	return false
}

// sleepCtx waits, or returns early when ctx ends.
func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (s *Session) tryKW1281(ctx context.Context, line kline.Line, step stepFunc, addr byte) error {
	step("VAG KW1281, module 0x%02X (5-baud init)", addr)
	baud := 0
	if s.Config.Baud == 9600 || s.Config.Baud == 10400 || s.Config.Baud == 4800 || s.Config.Baud == 1200 {
		baud = s.Config.Baud
	}
	c, err := kw1281.Connect(ctx, line, addr, baud, s.log)
	if err != nil {
		return err
	}
	s.addECU(ecu.NewKW1281Handler(c))
	return nil
}

// ---------- ELM327 ----------

func (s *Session) connectELM(ctx context.Context, step stepFunc) error {
	var dev *elm327.Device
	if s.Config.Adapter == AdapterELMWiFi {
		addr := s.Config.Port
		if addr == "" {
			addr = "192.168.0.10:35000"
		}
		step("connecting to Wi-Fi adapter %s", addr)
		p, err := elm327.DialTCP(addr, 5*time.Second)
		if err != nil {
			return err
		}
		if dev, err = elm327.Open(ctx, p, s.log); err != nil {
			p.Close()
			return err
		}
	} else if s.Config.Adapter == AdapterELMBLE {
		step("connecting to Bluetooth LE adapter %s", s.Config.Port)
		p, err := ble.Open(ctx, s.Config.Port)
		if err != nil {
			return err
		}
		if dev, err = elm327.Open(ctx, p, s.log); err != nil {
			p.Close()
			return err
		}
	} else {
		bauds := []int{38400, 9600, 115200, 57600, 230400, 500000}
		probe := true
		switch {
		case s.Config.Baud > 0:
			bauds, probe = []int{s.Config.Baud}, false
		case bluetoothPort(s.Config.Port):
			// A Bluetooth serial port works at any speed, and every
			// opening connects anew, which takes seconds.
			bauds, probe = []int{38400}, false
		}
		var lastErr error
		for i, b := range bauds {
			step("ELM327 on %s at %d baud", s.Config.Port, b)
			p, err := serial.Open(s.Config.Port, serial.Config{Baud: b, DTR: true, RTS: true})
			if err != nil {
				return err
			}
			// A quick look first; the last speed gets the full reset
			// anyway (some clones answer only after ATZ).
			if probe && i < len(bauds)-1 && !elm327.Probe(ctx, p) {
				p.Close()
				lastErr = fmt.Errorf("no answer at %d baud", b)
				continue
			}
			d, err := elm327.Open(ctx, p, s.log)
			if err == nil {
				dev = d
				break
			}
			p.Close()
			lastErr = err
		}
		if dev == nil {
			return fmt.Errorf("no ELM327 answered on %s: %v", s.Config.Port, lastErr)
		}
	}
	s.closers = append(s.closers, dev)
	s.Adapter = dev.Name()
	s.voltage = dev.Voltage
	cfg := s.Config
	obdTry := func() error {
		step("searching for the OBD-II protocol (ELM327 automatic)")
		ch, err := dev.Open(ctx, elm327.Spec{Proto: '0', Functional: true})
		if err == nil {
			var h *obd.Handler
			if h, err = obd.NewHandler(ctx, ch); err == nil {
				s.addECU(h)
				return nil
			}
		}
		// The automatic search asks 01 00, which a car with OBD on UDS
		// (SAE J1979-2) does not answer: try its CAN protocols directly.
		for _, p := range []byte{'6', '7', '8', '9'} {
			if ctx.Err() != nil {
				break
			}
			step("OBD on UDS (SAE J1979-2), %s", elm327.ProtocolName(p))
			uch, uerr := dev.Open(ctx, elm327.Spec{Proto: p, Functional: true})
			if uerr != nil {
				continue
			}
			if h, uerr := obd.NewUDSHandler(ctx, uch); uerr == nil {
				s.addECU(h)
				return nil
			}
		}
		return err
	}
	kwpTry := func(profile string) func() error {
		return func() error { return s.elmKWP(ctx, dev, step, byte(hexValue(cfg.Address, 0x10)), profile) }
	}
	switch cfg.Profile {
	case ProfileOBD:
		return obdTry()
	case ProfileAuto:
		// Euro-2 controllers of VAZ, GAZ and UAZ (Январь-7.2, M7.9.7)
		// speak KWP2000 but not OBD-II.
		return attempt(ctx, []func() error{obdTry, kwpTry("ru-kwp")})
	case ProfileRuAuto:
		return attempt(ctx, []func() error{kwpTry("ru-kwp"), obdTry})
	case ProfileRuKWP:
		return kwpTry("ru-kwp")()
	case ProfileKWP:
		return kwpTry("")()
	case ProfileMoto:
		// Euro 4/5 motorcycles answer OBD; older Suzuki and Kawasaki ask
		// for a header the ELM327 may not be able to send, so they come
		// second.
		if cfg.Address != "" {
			return kwpTry("moto")()
		}
		moto := func(addr byte) func() error {
			return func() error { return s.elmKWP(ctx, dev, step, addr, "moto") }
		}
		return attempt(ctx, []func() error{obdTry, moto(0x12), moto(0x11)})
	case ProfileUDS:
		tx, rx := hexValue(cfg.TxID, 0x7E0), hexValue(cfg.RxID, 0x7E8)
		proto := byte('6')
		ext := tx > 0x7FF
		switch {
		case ext && cfg.Bitrate == 250000:
			proto = '9'
		case ext:
			proto = '7'
		case cfg.Bitrate == 250000:
			proto = '8'
		}
		step("UDS %X/%X through the ELM327", tx, rx)
		ch, err := dev.Open(ctx, elm327.Spec{Proto: proto, Header: fmt.Sprintf("%X", tx), RxFilter: fmt.Sprintf("%X", rx), FlowHeader: fmt.Sprintf("%X", tx), Target: uint32(tx)})
		if err != nil {
			return err
		}
		return s.addUDS(ctx, ch, step)
	case ProfileJ1939:
		return s.elmCAN(ctx, dev, step, true)
	case ProfileMonitor:
		return s.elmCAN(ctx, dev, step, false)
	}
	return fmt.Errorf("the ELM327 cannot do profile %q: Микас-5.4/7.1 and VW KW1281 need a KKL cable, VW TP 2.0 a CAN adapter", cfg.Profile)
}

// elmListen is how long the ELM327 listens at a bit rate for traffic.
var elmListen = 2 * time.Second

// elmCAN listens to the CAN bus through the ELM327 (AT MA): the bus
// monitor, or J1939 with the requests sent by the adapter's own J1939
// support. The adapter listens silently (no acknowledgements, no error
// frames), so a wrong bit rate tried first disturbs nothing.
func (s *Session) elmCAN(ctx context.Context, dev *elm327.Device, step stepFunc, j1939Mode bool) error {
	bitrates := []int{500000, 250000}
	if j1939Mode {
		bitrates = []int{250000, 500000}
	}
	if s.Config.Bitrate > 0 {
		bitrates = []int{s.Config.Bitrate}
	}
	open := func(br int) (*elm327.Bus, *can.Mux, bool, error) {
		step("listening to the CAN bus at %d kbit/s through the ELM327 (AT MA)", br/1000)
		bus, err := dev.OpenBus(ctx, elm327.BusConfig{Bitrate: br, J1939: j1939Mode})
		if err != nil {
			return nil, nil, false, err
		}
		mux := can.NewMux(bus, s.log)
		sub := mux.Subscribe(nil, 16)
		_, err = sub.Recv(ctx, elmListen)
		sub.Close()
		return bus, mux, err == nil, nil
	}
	var errs []string
	for _, br := range bitrates {
		if err := ctx.Err(); err != nil {
			return err
		}
		bus, mux, heard, err := open(br)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		if !heard {
			mux.Close()
			errs = append(errs, fmt.Sprintf("nothing heard at %d kbit/s", br/1000))
			continue
		}
		s.useELMBus(bus, mux, br)
		if !j1939Mode {
			return nil
		}
		return s.elmJ1939(ctx, bus, mux, step)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if j1939Mode {
		return fmt.Errorf("no J1939 traffic through the ELM327 (%s): is the ignition on, and the adapter on the 9-pin diagnostic connector (through an adapter cable)?", strings.Join(errs, "; "))
	}
	// A quiet bus (a car whose gateway only answers questions) can still
	// be watched: at the first bit rate.
	bus, mux, _, err := open(bitrates[0])
	if err != nil {
		return err
	}
	journal.Infof(s.log, "app", "the bus is quiet: the monitor stays at %d kbit/s", bitrates[0]/1000)
	s.useELMBus(bus, mux, bitrates[0])
	return nil
}

// useELMBus makes an ELM327 listening to the bus the session's CAN bus.
// The device is the bus's now: the voltage is read through it.
func (s *Session) useELMBus(bus *elm327.Bus, mux *can.Mux, br int) {
	s.mux, s.canBitrate = mux, br
	s.voltage = bus.Voltage
}

// elmJ1939 runs J1939 on an ELM327 that listens to the bus.
func (s *Session) elmJ1939(ctx context.Context, bus *elm327.Bus, mux *can.Mux, step stepFunc) error {
	step("listening for J1939 traffic")
	h := j1939.NewHandler(j1939.NewCANLink(mux, j1939.AddrTool1, s.log))
	notes := i18n.T("Through an ELM327: values come from what the adapter manages to print (on a busy bus a cheap one shows only part of it), every request takes about a second. Not yet tried on a real truck.",
		"Через ELM327: значения приходят из того, что адаптер успевает вывести (на загруженной шине дешёвый показывает только часть), каждый запрос занимает около секунды. На реальном грузовике ещё не проверялось.")
	if !bus.Requests() {
		notes = i18n.T("Through an ELM327 without the J1939 protocol: it only listens. Live values and active codes (DM1) come from what the units broadcast; identification, stored codes and clearing need an adapter with J1939 (AT SP A). Not yet tried on a real truck.",
			"Через ELM327 без протокола J1939: он только слушает. Параметры и активные ошибки (DM1) берутся из того, что блоки рассылают сами; идентификация, сохранённые ошибки и сброс требуют адаптера с J1939 (AT SP A). На реальном грузовике ещё не проверялось.")
	}
	h.SetNotes(notes)
	deadline := time.Now().Add(3 * time.Second)
	for h.Describe().Address == "" {
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			h.Close()
			return errors.New("the ELM327 hears frames, but no J1939 traffic")
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.addECU(h)
	return nil
}

// elmKWP connects a KWP2000 control unit through an ELM327.
func (s *Session) elmKWP(ctx context.Context, dev *elm327.Device, step stepFunc, addr byte, profile string) error {
	proto := byte('5')
	if s.Config.Init == "slow" {
		proto = '4'
	}
	step("KWP2000 address 0x%02X through the ELM327", addr)
	ch, err := dev.Open(ctx, elm327.Spec{Proto: proto, Header: fmt.Sprintf("81 %02X F1", addr),
		InitAddr: fmt.Sprintf("%02X", addr), WakeMsg: fmt.Sprintf("81 %02X F1 3E", addr), FastInit: proto == '5',
		Name: fmt.Sprintf("ISO 14230 KWP2000, address 0x%02X", addr), Target: uint32(addr)})
	if err != nil {
		return err
	}
	if _, err := diag.Request(ctx, ch, []byte{0x3E, 0x01}, diag.DefaultTiming()); err != nil && !isNRC(err) {
		if _, err2 := diag.Request(ctx, ch, []byte{0x1A, 0x80}, diag.DefaultTiming()); err2 != nil && !isNRC(err2) {
			return fmt.Errorf("control unit 0x%02X does not answer through the ELM327: %v", addr, err)
		}
	}
	def := s.definition(s.Config.ECU)
	if def == nil {
		def = ecu.Builtin().MatchKWP(ctx, ch, "kwp2000", profile, int(addr), s.log)
	}
	s.addDef(ctx, ecu.NewDefHandler(ch, def, "kwp2000", fmt.Sprintf("KWP2000 control unit 0x%02X", addr)))
	return nil
}

// addDef adds a unit run by a description and opens the diagnostic
// session the description asks for (Kawasaki motorcycles answer nothing
// else before it).
func (s *Session) addDef(ctx context.Context, h *ecu.DefHandler) {
	if err := h.StartSession(ctx); err != nil {
		journal.Warnf(s.log, "ecu", "diagnostic session: %v", err)
	}
	s.addECU(h)
}

// newOBD connects the OBD-II system on a CAN channel: classic SAE J1979
// first, then OBD on UDS (SAE J1979-2), which cars of model year 2027
// on speak instead.
func newOBD(ctx context.Context, ch diag.Channel, step stepFunc) (*obd.Handler, error) {
	h, err := obd.NewHandler(ctx, ch)
	if err == nil || ctx.Err() != nil {
		return h, err
	}
	step("OBD on UDS (SAE J1979-2)")
	if hu, uerr := obd.NewUDSHandler(ctx, ch); uerr == nil {
		return hu, nil
	}
	return nil, err
}

func isNRC(err error) bool {
	var nr *diag.NegativeResponse
	return errors.As(err, &nr)
}

// addUDS probes a UDS control unit and adds it.
func (s *Session) addUDS(ctx context.Context, ch diag.Channel, step stepFunc) error {
	if _, err := diag.Request(ctx, ch, []byte{0x3E, 0x00}, diag.Timing{P2: time.Second, P2Ext: 3 * time.Second}); err != nil && !isNRC(err) {
		if _, err2 := diag.Request(ctx, ch, []byte{0x22, 0xF1, 0x90}, diag.DefaultTiming()); err2 != nil && !isNRC(err2) {
			return fmt.Errorf("UDS control unit does not answer: %v", err)
		}
	}
	def := s.definition(s.Config.ECU)
	s.addDef(ctx, ecu.NewDefHandler(ch, def, "uds", "UDS control unit"))
	return nil
}

// ---------- J2534 ----------

func (s *Session) connectJ2534(ctx context.Context, step stepFunc) error {
	devs, err := j2534.ListDevices()
	if err != nil {
		return err
	}
	// With no device named, the first one this build can load (a 32-bit
	// driver needs the 32-bit program).
	var dev *j2534.Device
	for _, usable := range []bool{true, false} {
		for i := range devs {
			if s.Config.Port == "" && usable && !devs[i].Usable {
				continue
			}
			if s.Config.Port == "" || devs[i].Name == s.Config.Port || devs[i].Library == s.Config.Port {
				dev = &devs[i]
				break
			}
		}
		if dev != nil {
			break
		}
	}
	if dev == nil {
		return errors.New("no J2534 interface is installed (install the driver from the interface manufacturer)")
	}
	step("opening J2534 interface %s", dev.Name)
	api, err := j2534.Open(*dev, s.log)
	if err != nil {
		return err
	}
	s.closers = append(s.closers, api)
	s.Adapter = dev.Name + " (J2534)"
	s.voltage = func(context.Context) (float64, error) { return api.Voltage() }
	cfg := s.Config
	bitrates := []int{500000, 250000}
	if cfg.Bitrate > 0 {
		bitrates = []int{cfg.Bitrate}
	}
	obdCAN := func() error {
		for _, br := range bitrates {
			for _, ext := range []bool{false, true} {
				step("OBD-II on CAN %d kbit/s, %s identifiers", br/1000, map[bool]string{false: "11-bit", true: "29-bit"}[ext])
				fc := isotp.OBDFunctional(ext)
				ch, err := api.OpenISO15765(br, ext, fc.TxID, j2534OBDRx(fc), fc.FlowTx, true)
				if err != nil {
					continue
				}
				h, err := newOBD(ctx, ch, step)
				if err == nil {
					s.addECU(h)
					return nil
				}
				ch.Close()
			}
		}
		return errors.New("no OBD-II answer on CAN")
	}
	obdK := func() error {
		step("OBD-II on ISO 14230-4 (fast init)")
		if ch, err := api.OpenKLine(j2534.ProtoISO14230, 10400, []byte{0xC1, 0x33, 0xF1}, true, 0x33); err == nil {
			if h, err := obd.NewHandler(ctx, ch); err == nil {
				s.addECU(h)
				return nil
			}
			ch.Close()
		}
		step("OBD-II on ISO 9141-2 (5-baud init)")
		if ch, err := api.OpenKLine(j2534.ProtoISO9141, 10400, []byte{0x68, 0x6A, 0xF1}, false, 0x33); err == nil {
			if h, err := obd.NewHandler(ctx, ch); err == nil {
				s.addECU(h)
				return nil
			}
			ch.Close()
		}
		for _, p := range []uint32{j2534.ProtoJ1850VPW, j2534.ProtoJ1850PWM} {
			step("OBD-II on SAE J1850 (%d)", p)
			if ch, err := api.OpenJ1850(p); err == nil {
				if h, err := obd.NewHandler(ctx, ch); err == nil {
					s.addECU(h)
					return nil
				}
				ch.Close()
			}
		}
		return errors.New("no OBD-II answer on K-Line or J1850")
	}
	switch cfg.Profile {
	case ProfileAuto, ProfileOBD, ProfileMoto:
		return attempt(ctx, []func() error{obdCAN, obdK})
	case ProfileRuKWP, ProfileKWP:
		addr := byte(hexValue(cfg.Address, 0x10))
		step("KWP2000 address 0x%02X through J2534", addr)
		ch, err := api.OpenKLine(j2534.ProtoISO14230, 10400, []byte{0x81, addr, 0xF1}, cfg.Init != "slow", addr)
		if err != nil {
			return err
		}
		profile := ""
		if cfg.Profile == ProfileRuKWP {
			profile = "ru-kwp"
		}
		if profile == "ru-kwp" {
			ch.SetP3Min(100 * time.Millisecond)
		}
		def := s.definition(cfg.ECU)
		if def == nil {
			def = ecu.Builtin().MatchKWP(ctx, ch, "kwp2000", profile, int(addr), s.log)
		}
		if def != nil && def.Link.P3MinMs > 0 {
			ch.SetP3Min(time.Duration(def.Link.P3MinMs) * time.Millisecond)
		}
		s.addDef(ctx, ecu.NewDefHandler(ch, def, "kwp2000", fmt.Sprintf("KWP2000 control unit 0x%02X", addr)))
		return nil
	case ProfileUDS:
		tx, rx := hexValue(cfg.TxID, 0x7E0), hexValue(cfg.RxID, 0x7E8)
		ext := tx > 0x7FF
		ch, err := api.OpenISO15765(bitrates[0], ext, tx, []uint32{rx}, func(uint32) uint32 { return tx }, false)
		if err != nil {
			return err
		}
		return s.addUDS(ctx, ch, step)
	case ProfileTP20, ProfileJ1939, ProfileMonitor:
		return s.connectCAN(ctx, step, func(br int) (can.Bus, error) { return api.OpenCAN(br) })
	}
	return fmt.Errorf("J2534 cannot do profile %q (Микас and KW1281 need a KKL cable)", cfg.Profile)
}

// ---------- raw CAN ----------

func (s *Session) openCANBus(br int) (can.Bus, error) {
	switch s.Config.Adapter {
	case AdapterSLCAN:
		baud := s.Config.Baud
		if baud == 0 {
			baud = 115200
		}
		p, err := serial.Open(s.Config.Port, serial.Config{Baud: baud})
		if err != nil {
			return nil, err
		}
		listen := s.Config.Profile == ProfileMonitor
		var b *slcan.Bus
		if s.Config.CANFD {
			b, err = slcan.OpenFD(p, br, s.Config.dataBitrate(), listen, s.log)
		} else {
			b, err = slcan.Open(p, br, listen, s.log)
		}
		if err != nil {
			p.Close()
			return nil, err
		}
		return b, nil
	case AdapterSocketCAN:
		b, err := socketcan.Open(s.Config.Port)
		if err == nil && s.Config.CANFD && !b.Info().FD {
			b.Close()
			return nil, fmt.Errorf("%s is not set up for CAN FD: ip link set %s type can bitrate %d dbitrate %d fd on", s.Config.Port, s.Config.Port, br, s.Config.dataBitrate())
		}
		return b, err
	case AdapterPCAN:
		ch := s.Config.Port
		if ch == "" {
			ch = "PCAN_USBBUS1"
		}
		if s.Config.CANFD {
			return pcan.OpenFD(ch, br, s.Config.dataBitrate())
		}
		return pcan.Open(ch, br)
	case AdapterKvaser:
		n, _ := strconv.Atoi(s.Config.Port)
		return kvaser.Open(n, br)
	}
	return nil, fmt.Errorf("adapter %s is not a CAN adapter", s.Config.Adapter)
}

// j2534OBDRx picks the answering identifiers a J2534 interface listens
// to for OBD-II. Interfaces take about ten flow control filters, so
// with 29-bit identifiers the usual addresses of emission related units
// are chosen: engine 0x10, gearbox 0x18, then the others in use.
func j2534OBDRx(fc isotp.Config) []uint32 {
	if !fc.Ext {
		return fc.RxIDs // 0x7E8..0x7EF
	}
	var out []uint32
	for _, a := range []uint32{0x10, 0x18, 0x11, 0x17, 0x28, 0x19, 0x1A, 0x1E, 0x00, 0x03} {
		out = append(out, 0x18DAF100|a)
	}
	return out
}

// openCANListen opens the adapter as a silent monitor: it sends no
// frames, no acknowledgements and no error frames. Adapters that cannot
// do that return can.ErrNoListen.
func (s *Session) openCANListen(br int) (can.Bus, error) {
	if s.Config.CANFD {
		return nil, can.ErrNoListen
	}
	switch s.Config.Adapter {
	case AdapterSLCAN:
		baud := s.Config.Baud
		if baud == 0 {
			baud = 115200
		}
		p, err := serial.Open(s.Config.Port, serial.Config{Baud: baud})
		if err != nil {
			return nil, err
		}
		b, err := slcan.Open(p, br, true, s.log)
		if err != nil {
			p.Close()
			return nil, err
		}
		return b, nil
	case AdapterPCAN:
		ch := s.Config.Port
		if ch == "" {
			ch = "PCAN_USBBUS1"
		}
		return pcan.OpenListen(ch, br)
	case AdapterKvaser:
		n, _ := strconv.Atoi(s.Config.Port)
		return kvaser.OpenSilent(n, br)
	}
	return nil, can.ErrNoListen
}

// sniffTime is how long the bit rate search listens at each rate.
const sniffTime = 400 * time.Millisecond

// sniffBitrate listens, without sending anything, for traffic at each
// bit rate in turn. A request at the wrong bit rate is a burst of error
// frames on the vehicle's bus: a truck at 250 kbit/s asked at 500 kbit/s
// first may store communication faults for it. It returns the rate at
// which frames were heard and whether they were J1939 messages; ok is
// false when the adapter cannot listen silently or the bus is quiet (a
// car whose gateway only answers questions).
func (s *Session) sniffBitrate(ctx context.Context, bitrates []int, listen func(int) (can.Bus, error), step stepFunc) (br int, isJ1939, ok bool) {
	for _, b := range bitrates {
		bus, err := listen(b)
		if err != nil {
			if !errors.Is(err, can.ErrNoListen) {
				journal.Warnf(s.log, "app", "listening at %d kbit/s: %v", b/1000, err)
			}
			return 0, false, false
		}
		step("listening at %d kbit/s without sending", b/1000)
		n, j := sniff(ctx, bus, sniffTime)
		bus.Close()
		if n > 0 {
			kind := "frames"
			if j {
				kind = "J1939 frames"
			}
			journal.Infof(s.log, "app", "heard %d %s at %d kbit/s", n, kind, b/1000)
			return b, j, true
		}
		if ctx.Err() != nil {
			return 0, false, false
		}
	}
	journal.Infof(s.log, "app", "the bus is quiet: asking at each bit rate")
	return 0, false, false
}

// j1939Broadcast are parameter groups every J1939 vehicle sends on its
// own: engine and transmission controllers, vehicle speed, temperatures,
// fault messages, address claims.
var j1939Broadcast = map[uint32]bool{
	0xF001: true, 0xF002: true, 0xF003: true, 0xF004: true, 0xF005: true,
	0xFEF1: true, 0xFEEE: true, 0xFEEF: true, 0xFEF2: true, 0xFEF5: true,
	0xFEF6: true, 0xFEF7: true, 0xFECA: true, 0xEE00: true, 0xFE6C: true,
	0xFEBF: true, 0xFEE5: true, 0xFEE9: true, 0xFEC1: true, 0xFEFC: true,
}

// sniff counts the frames heard within d (stopping once enough are in)
// and tells whether J1939 broadcasts were among them. Receive errors (a
// wrong bit rate) are listened through.
func sniff(ctx context.Context, bus can.Bus, d time.Duration) (n int, isJ1939 bool) {
	deadline := time.Now().Add(d)
	for n < 12 && ctx.Err() == nil {
		left := time.Until(deadline)
		if left <= 0 {
			break
		}
		f, err := bus.Recv(ctx, left)
		if err != nil {
			if !errors.Is(err, can.ErrTimeout) {
				time.Sleep(5 * time.Millisecond)
			}
			continue
		}
		if f.Echo {
			continue
		}
		n++
		if f.Ext {
			if pgn, _, _, _ := j1939.Decode(f.ID); j1939Broadcast[pgn] {
				isJ1939 = true
			}
		}
	}
	return n, isJ1939
}

func (s *Session) connectCAN(ctx context.Context, step stepFunc, open func(int) (can.Bus, error)) error {
	var listen func(int) (can.Bus, error)
	if open == nil {
		open, listen = s.openCANBus, s.openCANListen
	}
	cfg := s.Config
	bitrates := []int{500000, 250000}
	if cfg.Profile == ProfileJ1939 {
		bitrates = []int{250000, 500000}
	}
	if cfg.Bitrate > 0 {
		bitrates = []int{cfg.Bitrate}
	}
	j1939First := false
	if len(bitrates) > 1 && listen != nil {
		if br, j, ok := s.sniffBitrate(ctx, bitrates, listen, step); ok {
			bitrates, j1939First = []int{br}, j
		}
	}
	var errs []string
	busErrors := false
	for _, br := range bitrates {
		step("opening CAN at %d kbit/s", br/1000)
		bus, err := open(br)
		if err != nil {
			return err
		}
		mux := can.NewMux(bus, s.log)
		s.mux = mux
		if s.Adapter == "" {
			s.Adapter = bus.Info().Name
		}
		err = s.canProfiles(ctx, mux, br, step, j1939First)
		if err == nil {
			s.canBitrate = br
			return nil
		}
		busErrors = busErrors || errors.Is(err, can.ErrBusErrors)
		errs = append(errs, fmt.Sprintf("%d kbit/s: %v", br/1000, err))
		s.mu.Lock()
		s.ecus = nil
		s.mu.Unlock()
		mux.Close()
		s.mux = nil
	}
	if busErrors {
		// Keep the cause in the chain: the user interface explains it.
		return fmt.Errorf("%s: %w", strings.Join(errs, "; "), can.ErrBusErrors)
	}
	return errors.New(strings.Join(errs, "; "))
}

func (s *Session) canProfiles(ctx context.Context, mux *can.Mux, br int, step stepFunc, j1939First bool) error {
	cfg := s.Config
	obdTry := func() error {
		var why []string
		var cause error
		for _, ext := range []bool{false, true} {
			bits := map[bool]string{false: "11-bit", true: "29-bit"}[ext]
			step("OBD-II on CAN, %s identifiers", bits)
			c := isotp.OBDFunctional(ext)
			c.Bitrate = br
			conn := isotp.New(mux, c, s.log)
			h, err := newOBD(ctx, conn, step)
			if err == nil {
				s.addECU(h)
				return nil
			}
			conn.Close()
			// Silence is the usual "no"; anything else (the adapter
			// refusing to send, bus errors) is the real reason and
			// belongs in the journal.
			if ctx.Err() == nil && !diag.IsTimeout(err) {
				journal.Warnf(s.log, "app", "OBD-II on CAN, %s: %v", bits, err)
				why = append(why, fmt.Sprintf("%s: %v", bits, err))
				if errors.Is(err, can.ErrBusErrors) {
					cause = can.ErrBusErrors
				}
			}
		}
		if cause != nil {
			return fmt.Errorf("no OBD-II answer (%s): %w", strings.Join(why, "; "), cause)
		}
		if len(why) > 0 {
			return fmt.Errorf("no OBD-II answer (%s)", strings.Join(why, "; "))
		}
		return errors.New("no OBD-II answer")
	}
	j1939Try := func() error {
		step("listening for J1939 traffic")
		link := j1939.NewCANLink(mux, j1939.AddrTool1, s.log)
		_ = link.ClaimAddress(ctx)
		h := j1939.NewHandler(link)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if h.Describe().Address != "" {
				s.addECU(h)
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
		h.Close()
		return errors.New("no J1939 traffic")
	}
	switch cfg.Profile {
	case ProfileAuto:
		if j1939First {
			// The bus carries J1939 broadcasts: a truck or a bus.
			return attempt(ctx, []func() error{j1939Try, obdTry})
		}
		return attempt(ctx, []func() error{obdTry, j1939Try})
	case ProfileOBD, ProfileMoto:
		return obdTry()
	case ProfileUDS:
		tx, rx := hexValue(cfg.TxID, 0x7E0), hexValue(cfg.RxID, 0x7E8)
		c := isotp.DefaultConfig(tx, rx)
		c.Ext, c.Bitrate, c.FD = tx > 0x7FF, br, cfg.CANFD
		if c.FD {
			step("UDS %X/%X on CAN FD", tx, rx)
		} else {
			step("UDS %X/%X", tx, rx)
		}
		return s.addUDS(ctx, isotp.New(mux, c, s.log), step)
	case ProfileTP20:
		module := byte(hexValue(cfg.Address, 0x01))
		step("VW TP 2.0 channel to module 0x%02X", module)
		conn, err := tp20.Connect(ctx, mux, module, s.log)
		if err != nil {
			return err
		}
		h, err := ecu.NewVAGKWPHandler(ctx, conn)
		if err != nil {
			conn.Close()
			return err
		}
		s.addECU(h)
		return nil
	case ProfileJ1939:
		return j1939Try()
	case ProfileMonitor:
		return nil
	}
	return fmt.Errorf("CAN adapters cannot do profile %q (K-Line protocols need a KKL cable)", cfg.Profile)
}

// ---------- trucks, Ethernet ----------

// connectRP1210 opens J1939, J1708 or both. The J1939 profile falls back
// to J1708 when the bus has no J1939 traffic and the driver offers it;
// the automatic profile opens both, as trucks of about 1998-2007 have the
// engine on both and the brakes or the transmission often only on J1708.
func (s *Session) connectRP1210(ctx context.Context, step stepFunc) error {
	ads, err := rp1210.ListAdapters()
	if err != nil || len(ads) == 0 {
		return errors.New("no RP1210 adapter is installed")
	}
	a := ads[0]
	for _, x := range ads {
		if s.Config.Port == fmt.Sprintf("%s:%d", x.Implementation, x.DeviceID) || s.Config.Port == x.Description {
			a = x
		}
	}
	// A driver that lists no protocols may still have J1708.
	j1708 := a.HasProtocol("J1708") || len(a.Protocols) == 0
	switch s.Config.Profile {
	case ProfileJ1708:
		return s.rp1210J1708(ctx, a, step)
	case ProfileJ1939:
		err := s.rp1210J1939(ctx, a, step)
		if err == nil || !j1708 || ctx.Err() != nil {
			return err
		}
		step("no J1939: trying J1708/J1587 (trucks built before about 2007)")
		if err2 := s.rp1210J1708(ctx, a, step); err2 != nil {
			return fmt.Errorf("%v; %v", err, err2)
		}
		return nil
	}
	err1 := s.rp1210J1939(ctx, a, step)
	if !j1708 {
		return err1
	}
	err2 := s.rp1210J1708(ctx, a, step)
	switch {
	case err1 != nil && err2 != nil:
		return fmt.Errorf("%v; %v", err1, err2)
	case err1 != nil:
		journal.Infof(s.log, "app", "J1939: %v", err1)
	case err2 != nil:
		journal.Infof(s.log, "app", "J1708: %v", err2)
	}
	return nil
}

func (s *Session) rp1210J1939(ctx context.Context, a rp1210.Adapter, step stepFunc) error {
	step("opening RP1210 %s, J1939", a.Description)
	link, err := rp1210.OpenJ1939(a, j1939.AddrTool1, s.log)
	if err != nil {
		return err
	}
	s.Adapter = link.Name()
	step("listening for J1939 traffic")
	h := j1939.NewHandler(link)
	// Wait for the first message, so that a switched-off ignition or a
	// wrong connector is reported here and not as empty pages later.
	deadline := time.Now().Add(3 * time.Second)
	for h.Describe().Address == "" {
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			h.Close()
			return errors.New("the RP1210 adapter is connected, but there is no J1939 traffic (is the ignition on, and the adapter on the 9-pin diagnostic connector?)")
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.addECU(h)
	return nil
}

func (s *Session) rp1210J1708(ctx context.Context, a rp1210.Adapter, step stepFunc) error {
	step("opening RP1210 %s, J1708", a.Description)
	link, err := rp1210.OpenJ1708(a, s.log)
	if err != nil {
		return err
	}
	s.Adapter = link.Name()
	return s.addJ1708(ctx, link, step)
}

// addJ1708 waits for the units of a J1708 network: the engine sends its
// speed ten times a second, so silence means no connection.
func (s *Session) addJ1708(ctx context.Context, link j1587.Link, step stepFunc) error {
	step("listening for J1708/J1587 traffic")
	h := j1587.NewHandler(link)
	deadline := time.Now().Add(3 * time.Second)
	for h.Describe().Address == "" {
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			h.Close()
			return errors.New("the adapter is connected, but there is no J1708 traffic (is the ignition on, and the adapter on the diagnostic connector: 9-pin pins F and G, 6-pin pins A and B?)")
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Give the slower units a moment to be heard.
	time.Sleep(300 * time.Millisecond)
	step("J1708 units: %s", h.Describe().Address)
	s.addECU(h)
	return nil
}

func (s *Session) connectDoIP(ctx context.Context, step stepFunc) error {
	addr := s.Config.Port
	target := hexValue(s.Config.Address, 0)
	if addr == "" {
		step("searching for DoIP vehicles on the network")
		ents, err := doip.Discover(ctx, 2*time.Second)
		if err != nil || len(ents) == 0 {
			return fmt.Errorf("no DoIP vehicle found (connect the ENET cable and set a link-local IP): %v", err)
		}
		addr = ents[0].IP
		if target == 0 {
			target = uint32(ents[0].Logical)
		}
		step("found %s (VIN %s, address 0x%04X)", ents[0].IP, ents[0].VIN, ents[0].Logical)
	}
	if target == 0 {
		target = 0x1000
	}
	conn, err := doip.Dial(ctx, addr, doip.DefaultTester, uint16(target), s.log)
	if err != nil {
		return err
	}
	s.Adapter = "DoIP " + addr
	return s.addUDS(ctx, conn, step)
}

func (s *Session) connectHSFZ(ctx context.Context, step stepFunc) error {
	if s.Config.Port == "" {
		ids, _ := doip.DiscoverHSFZ(ctx, 2*time.Second)
		if len(ids) == 0 {
			return errors.New("no BMW found on the network; enter the vehicle IP address")
		}
		s.Config.Port = strings.SplitN(ids[0], ":", 2)[0]
	}
	target := byte(hexValue(s.Config.Address, doip.HSFZGateway))
	step("BMW ENET %s, control unit 0x%02X", s.Config.Port, target)
	conn, err := doip.DialHSFZ(ctx, s.Config.Port, target, s.log)
	if err != nil {
		return err
	}
	s.Adapter = "BMW ENET " + s.Config.Port
	return s.addUDS(ctx, conn, step)
}

// ---------- simulator ----------

// DefaultSimVariant picks the simulated vehicle for a profile.
func DefaultSimVariant(profile string) string {
	switch profile {
	case ProfileRuAuto, ProfileRuLegacy:
		return "gaz-mikas"
	case ProfileRuKWP:
		return "vaz-j72"
	case ProfileKWP:
		return "vaz-m154"
	case ProfileVAG:
		return "vag-kline"
	case ProfileTP20:
		return "vag-can"
	case ProfileJ1939:
		return "truck"
	case ProfileJ1708:
		return "truck-j1708"
	case ProfileMoto:
		return "moto-suzuki"
	}
	return "can"
}

func (s *Session) connectSim(ctx context.Context, step stepFunc) error {
	variant := s.Config.SimVariant
	if variant == "" {
		variant = DefaultSimVariant(s.Config.Profile)
	}
	step("starting simulated vehicle: %s", variant)
	w, err := sim.NewWorld(variant)
	if err != nil {
		return err
	}
	s.world = w
	s.Adapter = "Simulator (" + variant + ")"
	s.voltage = func(context.Context) (float64, error) { return w.Engine.State().BatteryV, nil }
	switch {
	case w.KLine != nil:
		if s.Config.Profile == ProfileAuto || s.Config.Profile == ProfileOBD {
			switch variant {
			case "gaz-mikas":
				s.Config.Profile = ProfileRuAuto
			case "vaz-m154", "vaz-r83":
				s.Config.Profile = ProfileRuKWP
			case "vag-kline":
				s.Config.Profile = ProfileVAG
			case "moto-suzuki", "moto-kawasaki", "moto-honda":
				s.Config.Profile = ProfileMoto
			}
		}
		return s.klineProfiles(ctx, w.KLine, step)
	case w.CAN != nil:
		if variant == "can-fd" {
			s.Config.CANFD = true
		}
		if s.Config.Profile == ProfileAuto {
			switch variant {
			case "can-fd":
				s.Config.Profile = ProfileUDS
			case "vag-can":
				s.Config.Profile = ProfileTP20
			case "truck":
				s.Config.Profile = ProfileJ1939
			}
		}
		if s.Config.Bitrate == 0 {
			s.Config.Bitrate = w.CAN.Bitrate
		}
		return s.connectCAN(ctx, step, func(int) (can.Bus, error) { return w.CAN.Endpoint("tester"), nil })
	case w.J1708 != nil:
		if s.Config.Profile == ProfileAuto || s.Config.Profile == ProfileJ1939 {
			s.Config.Profile = ProfileJ1708
		}
		return s.addJ1708(ctx, w.J1708.Link(), step)
	case w.DoIP != nil:
		s.Config.Port = w.DoIP.Addr()
		s.Config.Address = "1000"
		return s.connectDoIP(ctx, step)
	}
	return errors.New("simulator has no bus")
}
