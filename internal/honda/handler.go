package honda

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/hexutil"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// Family is the trouble code family of Honda PGM-FI.
const Family = dtc.FamilyHonda

// Tables.
const (
	TableID     = 0x00 // identification bytes of the control unit
	TableLive   = 0x11 // engine values: CB600F (PC41), CTX700
	TableLive2  = 0x10 // the same layout: CBR600RR (PC37), CBR1000RR (SC57)
	TableSwitch = 0xD1 // switches: neutral and clutch, side stand
)

// Live describes a value of the engine table (tables 10 and 11). Offset
// counts from the first data byte after 71 tt.
type Live struct {
	ID     string
	Name   i18n.Text
	Offset int
	Size   int // 1 or 2 (most significant byte first)
	Scale  float64
	Add    float64
	Unit   string
	Group  string
	Min    float64
	Max    float64
	Digits int
	OBD    string // the same quantity as an OBD-II PID, for gauges and the ELM327 bridge
	Note   i18n.Text
}

var noteSure = i18n.T("Layout of tables 10 and 11 from enthusiasts' notes; not yet checked on a motorcycle.",
	"Раскладка таблиц 10 и 11 из записей энтузиастов; на мотоцикле ещё не проверялась.")

// LiveParams are the known values of tables 10 and 11.
var LiveParams = []Live{
	{ID: "honda.rpm", Name: i18n.T("Engine speed", "Обороты двигателя"), Offset: 0, Size: 2, Scale: 1, Unit: "rpm", Group: "engine", Max: 16000, OBD: "0C"},
	{ID: "honda.tps_v", Name: i18n.T("Throttle position sensor voltage", "Напряжение датчика положения дроссельной заслонки"), Offset: 2, Size: 1, Scale: 5.0 / 256, Unit: "V", Group: "air", Max: 5, Digits: 2},
	{ID: "honda.tps", Name: i18n.T("Throttle opening", "Открытие дроссельной заслонки"), Offset: 3, Size: 1, Scale: 1 / 1.6, Unit: "%", Group: "air", Max: 100, Digits: 1, OBD: "11",
		Note: i18n.T("Scale uncertain: 160 is taken as fully open (one source divides by 16). Not yet checked on a motorcycle.",
			"Масштаб не установлен: 160 принято за полное открытие (в одном источнике деление на 16). На мотоцикле ещё не проверялось.")},
	{ID: "honda.ect_v", Name: i18n.T("Coolant temperature sensor voltage", "Напряжение датчика температуры охлаждающей жидкости"), Offset: 4, Size: 1, Scale: 5.0 / 256, Unit: "V", Group: "temperature", Max: 5, Digits: 2},
	{ID: "honda.ect", Name: i18n.T("Coolant temperature", "Температура охлаждающей жидкости"), Offset: 5, Size: 1, Scale: 1, Add: -40, Unit: "°C", Group: "temperature", Min: -40, Max: 150, OBD: "05"},
	{ID: "honda.iat_v", Name: i18n.T("Intake air temperature sensor voltage", "Напряжение датчика температуры воздуха на впуске"), Offset: 6, Size: 1, Scale: 5.0 / 256, Unit: "V", Group: "temperature", Max: 5, Digits: 2},
	{ID: "honda.iat", Name: i18n.T("Intake air temperature", "Температура воздуха на впуске"), Offset: 7, Size: 1, Scale: 1, Add: -40, Unit: "°C", Group: "temperature", Min: -40, Max: 120, OBD: "0F"},
	{ID: "honda.map_v", Name: i18n.T("Manifold pressure sensor voltage", "Напряжение датчика давления во впуске"), Offset: 8, Size: 1, Scale: 5.0 / 256, Unit: "V", Group: "air", Max: 5, Digits: 2},
	{ID: "honda.map", Name: i18n.T("Manifold absolute pressure", "Абсолютное давление во впуске"), Offset: 9, Size: 1, Scale: 1, Unit: "kPa", Group: "air", Max: 110, OBD: "0B"},
	{ID: "honda.battery", Name: i18n.T("Battery voltage", "Напряжение аккумулятора"), Offset: 12, Size: 1, Scale: 0.1, Unit: "V", Group: "electrical", Max: 18, Digits: 1, OBD: "42"},
	{ID: "honda.speed", Name: i18n.T("Vehicle speed", "Скорость"), Offset: 13, Size: 1, Scale: 1, Unit: "km/h", Group: "vehicle", Max: 300, OBD: "0D"},
	{ID: "honda.inj", Name: i18n.T("Injection time, raw value", "Время впрыска, необработанное значение"), Offset: 14, Size: 2, Scale: 1, Group: "fuel", Max: 65535,
		Note: i18n.T("The scale of this value is not known yet.", "Масштаб этого значения пока неизвестен.")},
}

// ParamSwitch is the switch state of table D1.
const ParamSwitch = "honda.switch"

// Decode reads a value from the data of a table.
func (p *Live) Decode(data []byte) (float64, bool) {
	if p.Offset+p.Size > len(data) {
		return 0, false
	}
	var raw uint32
	for i := 0; i < p.Size; i++ {
		raw = raw<<8 | uint32(data[p.Offset+i])
	}
	return float64(raw)*p.Scale + p.Add, true
}

// switchText names the switch state byte of table D1.
func switchText(b byte) (i18n.Text, bool) {
	switch b {
	case 0:
		return i18n.T("in gear", "передача включена"), true
	case 1:
		return i18n.T("neutral or clutch pulled", "нейтраль или выжато сцепление"), true
	case 3:
		return i18n.T("side stand down", "боковая подножка опущена"), true
	}
	return nil, false
}

// Code is one PGM-FI trouble code: main and sub code, as the dashboard
// blinks the main code and the HDS tester shows "main-sub".
type Code struct {
	Main, Sub byte
}

func (c Code) String() string { return fmt.Sprintf("%d-%d", c.Main, c.Sub) }

// ParseCodes reads a page of trouble codes: kind (74 or 73), page,
// a byte that is zero on an empty page, then main and sub code pairs.
func ParseCodes(payload []byte) (codes []Code, more bool) {
	if len(payload) < 3 {
		return nil, false
	}
	for i := 3; i+1 < len(payload); i += 2 {
		if payload[i] != 0 {
			codes = append(codes, Code{payload[i], payload[i+1]})
		}
	}
	return codes, payload[2] != 0
}

// maxPage is the last page of codes asked for.
const maxPage = 0x0B

// Handler presents a Honda PGM-FI control unit.
type Handler struct {
	link   *Link
	mu     sync.Mutex
	live   byte // the engine table this unit answers, 0 = none
	params []ecu.Param
	id     []byte
}

// NewHandler finds out which engine table the unit answers.
func NewHandler(ctx context.Context, link *Link) (*Handler, error) {
	h := &Handler{link: link}
	if id, err := link.Table(ctx, TableID); err == nil {
		h.id = id
	} else if ctx.Err() != nil {
		return nil, err
	}
	for _, t := range []byte{TableLive, TableLive2} {
		data, err := link.Table(ctx, t)
		if err == nil && len(data) >= 14 {
			h.live = t
			break
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if h.id == nil && h.live == 0 {
		return nil, errors.New("honda: the control unit answers, but no known table")
	}
	if h.live != 0 {
		for i := range LiveParams {
			p := &LiveParams[i]
			note := p.Note
			if note.Get("en") == "" {
				note = noteSure
			}
			h.params = append(h.params, ecu.Param{ID: p.ID, Name: p.Name, Unit: p.Unit, Group: p.Group,
				Min: p.Min, Max: p.Max, Kind: "num", Digits: p.Digits, OBD: p.OBD, Note: note})
		}
	}
	h.params = append(h.params, ecu.Param{ID: ParamSwitch, Name: i18n.T("Neutral, clutch and side stand switches", "Выключатели нейтрали, сцепления и подножки"),
		Group: "status", Kind: "text", Note: noteSure})
	return h, nil
}

func (h *Handler) Describe() ecu.Description {
	return ecu.Description{ID: "honda", Name: "Honda PGM-FI", Protocol: h.link.Name(), Address: "-",
		Family: Family, Status: "unverified",
		Notes: i18n.T("Honda's diagnostic protocol as enthusiasts worked it out (HondaECU, Honda_Keihin_KLine_Protocol, the Arduino forum); not yet tried on a motorcycle. Values come from tables 10 and 11 (CBR600RR, CBR1000RR, CB600F, CTX700 and similar); clearing the codes is not yet checked. Writing, flashing and the security access of the control unit are not done.",
			"Диагностический протокол Honda в том виде, в каком его разобрали энтузиасты (HondaECU, Honda_Keihin_KLine_Protocol, форум Arduino); на мотоцикле ещё не проверялся. Параметры берутся из таблиц 10 и 11 (CBR600RR, CBR1000RR, CB600F, CTX700 и похожие); сброс ошибок ещё не проверен. Запись, прошивка и доступ к защите блока не выполняются."),
		Capabilities: []string{ecu.CapDTC, ecu.CapClear, ecu.CapLive, ecu.CapRaw}}
}

func (h *Handler) Identify(ctx context.Context) ([]ecu.InfoItem, error) {
	items := []ecu.InfoItem{{Key: "protocol", Name: i18n.T("Protocol", "Протокол"), Value: h.link.Name()}}
	h.mu.Lock()
	id, live := h.id, h.live
	h.mu.Unlock()
	if id == nil {
		if d, err := h.link.Table(ctx, TableID); err == nil {
			id = d
			h.mu.Lock()
			h.id = d
			h.mu.Unlock()
		}
	}
	if len(id) > 0 {
		items = append(items, ecu.InfoItem{Key: "table00", Name: i18n.T("Control unit identification (table 00)", "Идентификация блока (таблица 00)"), Value: hexutil.Format(id)})
	}
	if live != 0 {
		items = append(items, ecu.InfoItem{Key: "livetable", Name: i18n.T("Table of engine values", "Таблица параметров двигателя"), Value: fmt.Sprintf("%02X", live)})
	}
	return items, nil
}

// ReadDTC reads the faults present now (74) and those stored before
// (73), page by page until an empty one.
func (h *Handler) ReadDTC(ctx context.Context) ([]dtc.DTC, error) {
	db := dtc.Default()
	var out []dtc.DTC
	at := map[string]int{}
	answered := false
	var lastErr error
	for _, kind := range []byte{CmdDTCNow, CmdDTCPast} {
		for page := byte(1); page <= maxPage; page++ {
			resp, err := h.link.Request(ctx, []byte{kind, page})
			if err != nil {
				lastErr = err
				break
			}
			answered = true
			codes, more := ParseCodes(resp)
			for _, c := range codes {
				key := c.String()
				i, seen := at[key]
				if !seen {
					i = len(out)
					at[key] = i
					d := dtc.DTC{Code: key, Raw: hexutil.Format(resp), Source: "Honda PGM-FI", Protocol: "Honda K-Line", Family: Family,
						Extra: map[string]string{"main": fmt.Sprint(c.Main), "sub": fmt.Sprint(c.Sub)}}
					if t, fam, ok := db.Describe(key, Family); ok && fam == Family {
						d.Desc, d.Known = t, true
					} else {
						d.Desc = i18n.T(fmt.Sprintf("PGM-FI code %s (the dashboard blinks %d)", key, c.Main),
							fmt.Sprintf("Код PGM-FI %s (на приборной панели мигает %d)", key, c.Main))
					}
					out = append(out, d)
				}
				d := &out[i]
				if kind == CmdDTCNow {
					d.Active, d.Confirmed = true, true
					d.Flags = appendFlag(d.Flags, dtc.FlagActive)
				} else {
					d.Confirmed = true
					if !d.Active {
						d.Flags = appendFlag(d.Flags, dtc.FlagHistory)
					}
				}
			}
			if !more || len(codes) == 0 {
				break
			}
		}
	}
	if !answered && lastErr != nil {
		return nil, lastErr
	}
	// A fault present now is not also "stored before".
	for i := range out {
		if out[i].Active {
			out[i].Flags = dropFlag(out[i].Flags, dtc.FlagHistory)
		}
	}
	return out, nil
}

func appendFlag(flags []string, f string) []string {
	for _, x := range flags {
		if x == f {
			return flags
		}
	}
	return append(flags, f)
}

func dropFlag(flags []string, f string) []string {
	out := flags[:0]
	for _, x := range flags {
		if x != f {
			out = append(out, x)
		}
	}
	return out
}

// ClearDTC sends 60 03, which enthusiasts report clears the stored
// faults; not yet checked on a motorcycle. A fault that is still there
// comes back at once.
func (h *Handler) ClearDTC(ctx context.Context) error {
	resp, err := h.link.Request(ctx, []byte{CmdClearDTC, 0x03})
	if err != nil {
		return err
	}
	if len(resp) < 1 || resp[0] != CmdClearDTC {
		return fmt.Errorf("honda: unexpected answer % X to clearing the codes; read them again to see what is left", resp)
	}
	return nil
}

func (h *Handler) Params() []ecu.Param { return h.params }

func (h *Handler) Read(ctx context.Context, ids []string) ([]ecu.Value, error) {
	var engine, sw bool
	for _, id := range ids {
		if id == ParamSwitch {
			sw = true
		} else if strings.HasPrefix(id, "honda.") {
			engine = true
		}
	}
	h.mu.Lock()
	live := h.live
	h.mu.Unlock()
	var data, swData []byte
	var errs []string
	if engine && live != 0 {
		d, err := h.link.Table(ctx, live)
		if err != nil {
			errs = append(errs, err.Error())
		}
		data = d
	}
	if sw {
		d, err := h.link.Table(ctx, TableSwitch)
		if err != nil {
			errs = append(errs, err.Error())
		}
		swData = d
	}
	if data == nil && swData == nil && len(errs) > 0 {
		return nil, errors.New(strings.Join(errs, "; "))
	}
	out := make([]ecu.Value, 0, len(ids))
	for _, id := range ids {
		v := ecu.Value{ID: id}
		if id == ParamSwitch {
			if len(swData) > 0 {
				v.Raw = fmt.Sprintf("%02X", swData[0])
				if t, ok := switchText(swData[0]); ok {
					v.L, v.OK = t, true
				} else {
					v.Text, v.OK = v.Raw, true
				}
			}
		} else {
			for i := range LiveParams {
				if LiveParams[i].ID == id {
					v.V, v.OK = LiveParams[i].Decode(data)
				}
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (h *Handler) Actuators() []ecu.Actuator { return nil }

func (h *Handler) Actuate(ctx context.Context, id, action string, value float64) (string, error) {
	return "", errors.New("honda: output tests are not supported")
}

// Raw sends a request payload (71 11 reads table 11) and returns the
// payload of the answer. Requests that write, flash or unlock the
// control unit are refused.
func (h *Handler) Raw(ctx context.Context, req []byte) ([]byte, error) {
	if len(req) == 0 || len(req) > 16 {
		return nil, errors.New("enter the request without the frame: 71 11 reads table 11, 74 01 the first page of faults")
	}
	return h.link.Request(ctx, req)
}

// DescribeRaw says what an answer of Raw is: the answers repeat the
// request.
func (h *Handler) DescribeRaw(req, resp []byte) i18n.Text {
	if len(resp) == 0 {
		return nil
	}
	switch resp[0] {
	case CmdTable:
		if len(resp) < 2 {
			break
		}
		if len(resp) == 2 {
			return i18n.T(fmt.Sprintf("table %02X: empty, the unit does not have it", resp[1]),
				fmt.Sprintf("таблица %02X: пустая, у блока её нет", resp[1]))
		}
		return i18n.T(fmt.Sprintf("table %02X, %d data bytes", resp[1], len(resp)-2),
			fmt.Sprintf("таблица %02X, байтов данных: %d", resp[1], len(resp)-2))
	case CmdDTCNow, CmdDTCPast:
		if len(resp) < 2 {
			break
		}
		codes, _ := ParseCodes(resp)
		list := make([]string, len(codes))
		for i, c := range codes {
			list[i] = c.String()
		}
		en, ru := "none", "нет"
		if len(list) > 0 {
			en = strings.Join(list, ", ")
			ru = en
		}
		if resp[0] == CmdDTCNow {
			return i18n.T(fmt.Sprintf("faults present now, page %d: %s", resp[1], en),
				fmt.Sprintf("текущие неисправности, страница %d: %s", resp[1], ru))
		}
		return i18n.T(fmt.Sprintf("faults stored before, page %d: %s", resp[1], en),
			fmt.Sprintf("сохранённые неисправности, страница %d: %s", resp[1], ru))
	case CmdClearDTC:
		return i18n.T("stored faults cleared", "сохранённые неисправности стёрты")
	case 0x00:
		return i18n.T("session started", "сеанс начат")
	}
	return nil
}

// KeepAlive reads the identification table: the unit falls asleep
// without requests.
func (h *Handler) KeepAlive(ctx context.Context) error {
	_, err := h.link.Table(ctx, TableID)
	return err
}

func (h *Handler) Close() error { return h.link.Close() }
