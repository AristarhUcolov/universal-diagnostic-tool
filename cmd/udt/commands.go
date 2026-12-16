package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/bridge"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/desktop"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/j2534"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/journal"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/repair"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/rp1210"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/serial"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/sim"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vehicle"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/version"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vin"
)

const helpText = `Universal Diagnostic Tool %s

  udt                      open the graphical interface
  udt ports                list serial ports (COM / tty) with recognised adapters
  udt adapters             list adapter kinds and installed J2534 / RP1210 drivers
  udt profiles             list vehicle profiles and simulated vehicles
  udt definitions          list control unit descriptions
  udt scan    [conn]       connect and show the control units with identification
  udt dtc     [conn] [-clear]       read (and clear) trouble codes
  udt live    [conn] [-params a,b] [-interval 500ms] [-count N]   print live values
  udt raw     [conn] "21 01" ...    send raw requests (hex)
  udt reset   [conn]       restart the control unit (ecuReset) and reconnect
  udt bridge  [conn] [-listen 0.0.0.0:35000] [-allow-writes]   share the connection as an ELM327 for apps
  udt lookup  P0130 ...    describe trouble codes offline
  udt vin     XTA21099043519846 ...   decode VINs offline (maker, country, year, check digit)
  udt version

Connection flags [conn]:
  -adapter sim|kkl|elm327|elm327-wifi|j2534|slcan|socketcan|pcan|kvaser|rp1210|doip|hsfz
  -port COM3 | /dev/ttyUSB0 | 192.168.0.10:35000 | can0 | <J2534 device name>
  -profile auto|obd|ru-auto|ru-kwp|ru-legacy|vag-kw1281|vag-tp20|uds|kwp|j1939|monitor
  -sim gaz-mikas|vaz-j72|vaz-m154|vaz-r83|obd-kline|vag-kline|can|vag-can|truck|doip
  -address 10   -init fast|slow   -bitrate 500000   -txid 7E0 -rxid 7E8   -ecu <definition id>
  -canfd -dbitrate 2000000          (UDS over CAN FD)
  -echo auto|on|off  -dtr on|off  -rts on|off  -initmode break|baud360   (KKL cable)
  -baud 38400   -lang ru|en   -v (print the journal)   -data <folder>

Examples:
  udt scan -adapter kkl -port COM3 -profile ru-auto        (GAZ/VAZ/UAZ with a KKL cable)
  udt dtc  -adapter elm327 -port COM5                      (any OBD-II car)
  udt live -adapter sim -sim gaz-mikas -params twat,freq,uacc

Support the project:
  https://ko-fi.com/AristarhUcolov
  https://buymeacoffee.com/aristarh.ucolov
  https://www.donationalerts.com/c/aristarh_ucolov
`

func runCommand(cmd string, args []string) int {
	switch cmd {
	case "help", "-h", "--help":
		fmt.Printf(helpText, version.Version)
		return 0
	case "version":
		fmt.Println(version.Name, version.Version)
		return 0
	case "ports":
		return cmdPorts()
	case "adapters":
		return cmdAdapters(langFlag("adapters", args))
	case "profiles":
		return cmdProfiles(langFlag("profiles", args))
	case "definitions":
		fs := flag.NewFlagSet("definitions", flag.ExitOnError)
		data := fs.String("data", "", "data folder with user control unit descriptions")
		_ = fs.Parse(args)
		loadUserData(*data)
		return cmdDefinitions()
	case "lookup":
		return cmdLookup(args)
	case "vin":
		return cmdVIN(args)
	case "scan", "dtc", "live", "raw", "bridge", "reset":
		return cmdSession(cmd, args)
	}
	fmt.Fprintf(os.Stderr, "unknown command %q; run \"udt help\"\n", cmd)
	return 2
}

// langFlag reads the only flag of the listing commands.
func langFlag(name string, args []string) string {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	l := fs.String("lang", "", "ru or en")
	_ = fs.Parse(args)
	return lang(*l)
}

func lang(flagValue string) string {
	if flagValue != "" {
		return i18n.Normalize(flagValue)
	}
	return i18n.Normalize(desktop.SystemLanguage())
}

func table() *tabwriter.Writer { return tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0) }

func cmdPorts() int {
	ports, err := serial.List()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(ports) == 0 {
		fmt.Println("No serial ports found. Plug the adapter in and install its driver (FTDI, CH340, CP210x, PL2303).")
		return 0
	}
	w := table()
	fmt.Fprintln(w, "PORT\tDESCRIPTION\tUSB ID\tCHIP / TYPICAL ADAPTERS")
	for _, p := range ports {
		id := ""
		if p.VID != "" {
			id = p.VID + ":" + p.PID
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.Name, p.Description, id, strings.Trim(p.Chip+" - "+p.Hint, " -"))
	}
	w.Flush()
	return 0
}

func cmdAdapters(l string) int {
	w := table()
	fmt.Fprintln(w, "ID\tADAPTER\tAVAILABLE\tEXAMPLES")
	for _, a := range vehicle.Adapters() {
		fmt.Fprintf(w, "%s\t%s\t%v\t%s\n", a.ID, a.Name.Get(l), a.Available, a.Examples)
	}
	w.Flush()
	if devs, _ := j2534.ListDevices(); len(devs) > 0 {
		fmt.Println("\nInstalled J2534 drivers:")
		for _, d := range devs {
			note := ""
			if !d.Usable {
				note = " - " + d.Reason
			}
			fmt.Printf("  %s (%s, %s)%s\n", d.Name, d.Vendor, d.Arch, note)
		}
	}
	if ads, _ := rp1210.ListAdapters(); len(ads) > 0 {
		fmt.Println("\nInstalled RP1210 adapters (use -port impl:deviceId):")
		for _, a := range ads {
			fmt.Printf("  %s:%d  %s (%s) %v\n", a.Implementation, a.DeviceID, a.Description, a.Vendor, a.Protocols)
		}
	}
	return 0
}

func cmdProfiles(l string) int {
	w := table()
	fmt.Fprintln(w, "PROFILE\tDESCRIPTION")
	for _, p := range vehicle.Profiles {
		fmt.Fprintf(w, "%s\t%s\n", p.ID, p.Name.Get(l))
	}
	w.Flush()
	fmt.Println("\nSimulated vehicles (-adapter sim -sim <id>):")
	for _, v := range sim.Variants {
		fmt.Printf("  %-10s %s\n", v.ID, v.Name.Get(l))
	}
	return 0
}

func cmdDefinitions() int {
	w := table()
	fmt.Fprintln(w, "ID\tNAME\tPROTOCOL\tSTATUS\tPARAMETERS")
	for _, d := range ecu.Builtin().Summaries() {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\n", d.ID, d.Name, d.Protocol, d.Status, d.Params)
	}
	w.Flush()
	for _, e := range ecu.Builtin().Errors() {
		fmt.Fprintln(os.Stderr, "definition error:", e)
	}
	return 0
}

func cmdLookup(args []string) int {
	fs := flag.NewFlagSet("lookup", flag.ExitOnError)
	langFlag := fs.String("lang", "", "ru or en")
	family := fs.String("family", "", "description set: ru-kwp, gaz-mikas, vag, ru-r83")
	_ = fs.Parse(args)
	l := lang(*langFlag)
	db := dtc.Default()
	for _, code := range fs.Args() {
		if *family != "" {
			if t, fam, ok := db.Describe(code, *family); ok {
				fmt.Printf("%s  %s  [%s]\n", strings.ToUpper(code), t.Get(l), fam)
				continue
			}
		}
		if ms := db.Lookup(code); len(ms) > 0 {
			for _, m := range ms {
				fmt.Printf("%s  %s  [%s]\n", m.Code, m.Desc.Get(l), m.Family)
			}
			continue
		}
		if dtc.IsSAE(code) {
			fmt.Printf("%s  (%s)\n", strings.ToUpper(code), dtc.SystemOf(strings.ToUpper(code)).Get(l))
		} else {
			fmt.Printf("%s  not found\n", code)
		}
	}
	return 0
}

func cmdVIN(args []string) int {
	fs := flag.NewFlagSet("vin", flag.ExitOnError)
	langFlag := fs.String("lang", "", "ru or en")
	_ = fs.Parse(args)
	l := lang(*langFlag)
	if fs.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: udt vin XTA21099043519846 ...")
		return 2
	}
	tt := func(en, ru string) string { return i18n.T(en, ru).Get(l) }
	code := 0
	for n, arg := range fs.Args() {
		if n > 0 {
			fmt.Println()
		}
		in := vin.Decode(arg)
		w := table()
		row := func(name, value string) {
			if value != "" {
				fmt.Fprintf(w, "%s\t%s\n", name, value)
			}
		}
		row("VIN", in.VIN)
		if in.Valid {
			row(tt("Format", "Формат"), tt("valid (17 characters)", "верный (17 символов)"))
		} else {
			row(tt("Format", "Формат"), tt("not a valid VIN", "это не правильный VIN"))
			code = 1
		}
		maker := in.Manufacturer
		if maker == "" {
			maker = tt("not in the table", "нет в таблице")
		}
		if in.Kind != "" {
			maker += ", " + vinKind(in.Kind, l)
		}
		row(tt("Manufacturer", "Изготовитель"), in.WMI+"  "+maker)
		row(tt("Region", "Регион"), in.Region.Get(l))
		row(tt("Country", "Страна"), in.Country.Get(l))
		if in.ModelYear > 0 {
			y := fmt.Sprint(in.ModelYear)
			if !in.YearSure {
				var other []string
				for _, x := range in.Years {
					if x != in.ModelYear {
						other = append(other, fmt.Sprint(x))
					}
				}
				if len(other) > 0 {
					y += "  " + tt("(probably; the character can also mean ", "(вероятно; символ может означать и ") + strings.Join(other, ", ") + ")"
				} else {
					y += "  " + tt("(probably: outside North America and China the year character is not mandatory)", "(вероятно: вне Северной Америки и Китая символ года не обязателен)")
				}
			}
			row(tt("Model year", "Модельный год"), y)
		}
		switch in.Check {
		case vin.CheckValid:
			row(tt("Check digit", "Контрольная цифра"), tt("correct", "верна"))
		case vin.CheckInvalid:
			row(tt("Check digit", "Контрольная цифра"), fmt.Sprintf(tt("does not match (the number gives %s)", "не совпадает (по номеру выходит %s)"), in.CheckExpected))
		default:
			if in.Valid {
				row(tt("Check digit", "Контрольная цифра"), tt("not used by this maker", "этот изготовитель её не использует"))
			}
		}
		row(tt("Plant", "Завод"), in.Plant)
		row(tt("Serial number", "Серийный номер"), in.Serial)
		w.Flush()
		for _, p := range in.Problems {
			fmt.Println("  ! " + p.Get(l))
		}
	}
	return code
}

func vinKind(k, l string) string {
	names := map[string]i18n.Text{
		"car":         i18n.T("passenger car", "легковой"),
		"light-truck": i18n.T("pickup / van", "пикап / фургон"),
		"truck":       i18n.T("truck", "грузовик"),
		"bus":         i18n.T("bus", "автобус"),
		"moto":        i18n.T("motorcycle", "мотоцикл"),
		"agri":        i18n.T("agricultural machine", "сельхозтехника"),
		"trailer":     i18n.T("trailer", "прицеп"),
	}
	if t, ok := names[k]; ok {
		return t.Get(l)
	}
	return k
}

type connFlags struct {
	cfg      vehicle.Config
	lang     string
	verbose  bool
	data     string
	dtr, rts string
}

func bindConn(fs *flag.FlagSet) *connFlags {
	c := &connFlags{}
	fs.StringVar(&c.cfg.Adapter, "adapter", "sim", "adapter kind")
	fs.StringVar(&c.cfg.Port, "port", "", "port, address or device")
	fs.StringVar(&c.cfg.Profile, "profile", "auto", "vehicle profile")
	fs.StringVar(&c.cfg.SimVariant, "sim", "", "simulated vehicle")
	fs.StringVar(&c.cfg.Address, "address", "", "control unit address (hex)")
	fs.StringVar(&c.cfg.Init, "init", "", "K-Line init: fast or slow")
	fs.IntVar(&c.cfg.Bitrate, "bitrate", 0, "CAN bit rate")
	fs.StringVar(&c.cfg.TxID, "txid", "", "UDS request id (hex)")
	fs.StringVar(&c.cfg.RxID, "rxid", "", "UDS response id (hex)")
	fs.StringVar(&c.cfg.ECU, "ecu", "", "force a control unit description")
	fs.IntVar(&c.cfg.Baud, "baud", 0, "serial speed of the adapter")
	fs.BoolVar(&c.cfg.CANFD, "canfd", false, "UDS over CAN FD")
	fs.IntVar(&c.cfg.DataBitrate, "dbitrate", 0, "CAN FD data phase bit rate (default 2000000)")
	fs.StringVar(&c.cfg.Echo, "echo", "", "KKL cable echo: auto, on, off")
	fs.StringVar(&c.dtr, "dtr", "", "KKL cable DTR line: on or off (default on)")
	fs.StringVar(&c.rts, "rts", "", "KKL cable RTS line: on or off (default off)")
	fs.StringVar(&c.cfg.InitMode, "initmode", "", "K-Line wake-up: break or baud360")
	fs.StringVar(&c.lang, "lang", "", "output language: ru or en")
	fs.BoolVar(&c.verbose, "v", false, "print the communication journal")
	fs.StringVar(&c.data, "data", "", "data folder with user control unit descriptions (default: as the interface)")
	return c
}

// finish applies the flags that need checking after parsing.
func (c *connFlags) finish() error {
	for _, f := range []struct {
		name, v string
		dst     **bool
	}{{"dtr", c.dtr, &c.cfg.DTR}, {"rts", c.rts, &c.cfg.RTS}} {
		switch strings.ToLower(f.v) {
		case "":
		case "on", "1", "true":
			b := true
			*f.dst = &b
		case "off", "0", "false":
			b := false
			*f.dst = &b
		default:
			return fmt.Errorf("-%s must be on or off", f.name)
		}
	}
	for _, err := range loadUserData(c.data) {
		fmt.Fprintln(os.Stderr, "definition error:", err)
	}
	return nil
}

// printLogger prints journal entries to stderr.
type printLogger struct{}

func (printLogger) Log(e journal.Entry) {
	if len(e.Data) > 0 {
		fmt.Fprintf(os.Stderr, "%s %-5s %-7s %-6s %s  %s\n", time.Now().Format("15:04:05.000"), e.Kind, e.Layer, e.Addr, hexutil.Format(e.Data), e.Text)
		return
	}
	fmt.Fprintf(os.Stderr, "%s %-5s %-7s %s\n", time.Now().Format("15:04:05.000"), e.Kind, e.Layer, e.Text)
}

func cmdSession(cmd string, args []string) int {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	c := bindConn(fs)
	clearFlag := fs.Bool("clear", false, "clear the trouble codes after reading (dtc)")
	params := fs.String("params", "", "comma-separated parameter ids (live); empty = the first 8")
	interval := fs.Duration("interval", 500*time.Millisecond, "live update interval")
	count := fs.Int("count", 0, "number of live updates (0 = until Ctrl+C)")
	listen := fs.String("listen", "0.0.0.0:35000", "bridge address")
	allowWrites := fs.Bool("allow-writes", false, "bridge: let apps write, run routines and outputs (default: reading only)")
	_ = fs.Parse(args)
	l := lang(c.lang)
	if err := c.finish(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}

	ctx, cancel := signalContext()
	defer cancel()
	var log journal.Logger = journal.Discard
	if c.verbose {
		log = printLogger{}
	}
	fmt.Fprintf(os.Stderr, "connecting (%s, %s)...\n", c.cfg.Adapter, c.cfg.Profile)
	sess, err := vehicle.Connect(ctx, c.cfg, log, func(step string) { fmt.Fprintln(os.Stderr, "  "+step) })
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	defer sess.Close()
	e, _ := sess.ECU("")
	h := e.Handler()

	switch cmd {
	case "scan":
		for _, en := range sess.ECUs() {
			d := en.Handler().Describe()
			fmt.Printf("\n[%s] %s\n  protocol: %s\n  address:  %s\n  status:   %s\n", en.ID, d.Name, d.Protocol, d.Address, d.Status)
			items, err := en.Handler().Identify(ctx)
			if err != nil {
				fmt.Println("  identification failed:", err)
			}
			for _, it := range items {
				fmt.Printf("  %-28s %s\n", it.Name.Get(l)+":", it.Value)
			}
		}
		if v, err := sess.Voltage(ctx); err == nil {
			fmt.Printf("\nsupply voltage: %.1f V\n", v)
		}
	case "dtc":
		for _, en := range sess.ECUs() {
			codes, err := en.Handler().ReadDTC(ctx)
			if err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				return 1
			}
			fmt.Printf("%s: %d trouble code(s)\n", en.Handler().Describe().Name, len(codes))
			for _, d := range codes {
				var flags []string
				for _, f := range d.Flags {
					flags = append(flags, dtc.FlagNames[f].Get(l))
				}
				fmt.Printf("  %-12s %s", d.Code, d.Desc.Get(l))
				if !d.Detail.Empty() {
					fmt.Printf(" - %s", d.Detail.Get(l))
				}
				if len(flags) > 0 {
					fmt.Printf(" [%s]", strings.Join(flags, ", "))
				}
				fmt.Println()
				if h := repair.Get(repair.Match(d.Code, d.Desc)); h != nil {
					fmt.Printf("  %-12s -> %s\n", "", h.Title.Get(l))
				}
			}
			if *clearFlag {
				if err := en.Handler().ClearDTC(ctx); err != nil {
					fmt.Fprintln(os.Stderr, "clear failed:", err)
					return 1
				}
				fmt.Println("  trouble codes cleared")
			}
		}
	case "live":
		ps := h.Params()
		index := ecu.ParamIndex(ps)
		var ids []string
		if *params != "" {
			for _, id := range strings.Split(*params, ",") {
				ids = append(ids, strings.TrimSpace(id))
			}
		} else {
			for _, p := range ps {
				if len(ids) < 8 && p.Kind == "num" {
					ids = append(ids, p.ID)
				}
			}
		}
		if len(ids) == 0 {
			fmt.Println("this control unit has no live parameters; available:", len(ps))
			return 1
		}
		for _, id := range ids {
			if p, ok := index[id]; ok {
				fmt.Printf("%s = %s [%s]\n", id, p.Name.Get(l), p.Unit)
			} else {
				fmt.Fprintf(os.Stderr, "unknown parameter %q (run without -params to see the first ones)\n", id)
			}
		}
		for n := 0; *count == 0 || n < *count; n++ {
			vals, err := h.Read(ctx, ids)
			if err != nil {
				if ctx.Err() != nil {
					return 0
				}
				fmt.Fprintln(os.Stderr, "read error:", err)
				time.Sleep(time.Second)
				continue
			}
			var parts []string
			for _, v := range vals {
				s := "-"
				switch {
				case v.OK && v.Text != "":
					s = v.Text
				case v.OK:
					s = strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", v.V), "0"), ".")
				}
				parts = append(parts, v.ID+"="+s)
			}
			fmt.Println(time.Now().Format("15:04:05.000"), strings.Join(parts, "  "))
			select {
			case <-ctx.Done():
				return 0
			case <-time.After(*interval):
			}
		}
	case "reset":
		rs, ok := h.(ecu.Resetter)
		if !ok {
			fmt.Fprintln(os.Stderr, "this control unit cannot be restarted from the program")
			return 1
		}
		start := time.Now()
		if err := rs.Reset(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "restart failed:", err)
			return 1
		}
		fmt.Printf("control unit restarted, communication restored (%.1f s)\n", time.Since(start).Seconds())
	case "raw":
		for _, a := range fs.Args() {
			req, err := hexutil.Parse(a)
			if err != nil || len(req) == 0 {
				fmt.Fprintln(os.Stderr, "bad hex:", a)
				continue
			}
			resp, err := h.Raw(ctx, req)
			fmt.Printf("> %s\n", hexutil.Format(req))
			if len(resp) > 0 {
				fmt.Printf("< %s   %s\n", hexutil.Format(resp), hexutil.Printable(resp))
			}
			if err != nil {
				fmt.Println("!", err)
			}
		}
	case "bridge":
		b, err := bridge.Start(*listen, func() *vehicle.Session { return sess }, log, *allowWrites)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer b.Close()
		fmt.Printf("ELM327 bridge on %s - connect your app to this computer's IP, port %s. Ctrl+C to stop.\n",
			b.Addr(), b.Addr()[strings.LastIndex(b.Addr(), ":")+1:])
		<-ctx.Done()
	}
	return 0
}
