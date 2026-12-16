package server

import (
	"context"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/dtc"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/ecu"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/repair"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/settings"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/version"
	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/vin"
)

type reportECU struct {
	Desc     ecu.Description
	Items    []ecu.InfoItem
	Codes    []dtc.DTC
	CodesErr string
	Values   []reportValue
	Freeze   []reportValue // values the unit stored together with a code
	Monitors []ecu.Monitor
	HasMIL   bool // the unit told the state of its warning lamp
	MIL      bool
	Hints    []*repair.Hint // advice for the codes, each once
}

type reportValue struct {
	Name, Value, Unit string
}

// reportSummary is the first block of the report, the part the owner of
// the vehicle reads.
type reportSummary struct {
	Units, Codes, Active, NotReady, Unread int
	MIL, HasMIL                            bool
}

var reportLabels = map[string]map[string]string{
	"en": {"title": "Diagnostic report", "vehicle": "Connection", "adapter": "Adapter", "date": "Date",
		"unit": "Control unit", "ident": "Identification", "codes": "Trouble codes", "none": "No trouble codes stored.",
		"values": "Live values at the time of the report", "readiness": "Readiness monitors", "ready": "complete",
		"notready": "not complete", "code": "Code", "desc": "Description", "status": "Status", "detail": "Detail",
		"footer": "Created with Universal Diagnostic Tool", "print": "Print / save as PDF", "protocol": "Protocol",
		"whatcheck": "What to check", "causes": "Possible causes", "checks": "How to check", "stop": "driving on is risky",
		"hintnote": "General advice; the repair manual of your car has the final word.",
		"summary":  "Summary", "units": "Control units", "codesN": "Trouble codes", "activeN": "active now",
		"unread": "control units whose codes could not be read", "mil": "Warning lamp (MIL)", "milOn": "on", "milOff": "off",
		"notreadyN": "Readiness monitors not complete", "freeze": "Freeze frame: values when the code was stored",
		"car": "Vehicle", "maker": "Manufacturer", "country": "Country", "year": "Model year", "probably": "most likely",
		"on": "on", "off": "off", "together": "What the codes point to together"},
	"ru": {"title": "Отчёт о диагностике", "vehicle": "Подключение", "adapter": "Адаптер", "date": "Дата",
		"unit": "Блок управления", "ident": "Идентификация", "codes": "Коды неисправностей", "none": "Кодов неисправностей нет.",
		"values": "Параметры на момент отчёта", "readiness": "Мониторы готовности", "ready": "завершён",
		"notready": "не завершён", "code": "Код", "desc": "Описание", "status": "Статус", "detail": "Уточнение",
		"footer": "Создано программой Universal Diagnostic Tool", "print": "Печать / сохранить в PDF", "protocol": "Протокол",
		"whatcheck": "Что проверить", "causes": "Возможные причины", "checks": "Как проверить", "stop": "дальнейшая езда опасна",
		"hintnote": "Общие рекомендации; окончательное слово — за руководством по ремонту вашего автомобиля.",
		"summary":  "Итог", "units": "Блоков управления", "codesN": "Кодов неисправностей", "activeN": "активных сейчас",
		"unread": "блоков, коды которых прочитать не удалось", "mil": "Лампа неисправности (MIL)", "milOn": "горит", "milOff": "не горит",
		"notreadyN": "Незавершённых мониторов готовности", "freeze": "Стоп-кадр: значения в момент записи кода",
		"car": "Транспортное средство", "maker": "Производитель", "country": "Страна", "year": "Модельный год", "probably": "вероятнее всего",
		"on": "вкл.", "off": "выкл.", "together": "На что указывают коды вместе"},
}

const reportHTML = `<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.L.title}} - {{.Date}}</title>
<style>
body{font:14px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;margin:24px auto;max-width:960px;padding:0 16px;color:#1d2330;background:#fff}
h1{font-size:24px;margin:0 0 4px}h2{font-size:18px;margin:28px 0 8px;border-bottom:2px solid #1d2330;padding-bottom:4px}
h3{font-size:15px;margin:18px 0 6px}table{border-collapse:collapse;width:100%;margin:6px 0 12px}
td,th{border:1px solid #c9ced8;padding:5px 8px;text-align:left;vertical-align:top}th{background:#eef1f6}
.muted{color:#5a6475}.code{font-family:ui-monospace,Consolas,monospace;font-weight:600;white-space:nowrap}
.flag{display:inline-block;border:1px solid #9aa3b2;border-radius:4px;padding:0 5px;margin:1px;font-size:12px}
.bad{color:#b42318}.ok{color:#1a7f37}.hint{border-left:3px solid #c9ced8;padding:2px 0 2px 12px;margin:10px 0;break-inside:avoid}
.hint p{margin:4px 0}.hint ul,.hint ol{margin:2px 0 6px;padding-left:22px}
.sum{display:flex;flex-wrap:wrap;gap:10px;margin:8px 0 4px}.sum div{border:1px solid #c9ced8;border-radius:6px;padding:6px 12px;min-width:140px}
.sum b{display:block;font-size:20px}.num{text-align:right;white-space:nowrap}
@media print{.noprint{display:none}body{margin:0}h2{break-after:avoid}table{break-inside:auto}tr{break-inside:avoid}}
</style></head><body>
<p class="noprint"><button onclick="window.print()">{{.L.print}}</button></p>
<h1>{{.L.title}}</h1>
<p class="muted">{{.L.date}}: {{.Date}} · {{.L.adapter}}: {{.Adapter}} · {{.Version}}</p>
{{with .Vehicle}}<h2>{{$.L.car}}</h2><table>
<tr><th>VIN</th><td class="code">{{.VIN}}</td></tr>
{{if .Manufacturer}}<tr><th>{{$.L.maker}}</th><td>{{.Manufacturer}}</td></tr>{{end}}
{{if .Country}}<tr><th>{{$.L.country}}</th><td>{{tr .Country}}</td></tr>{{end}}
{{if .ModelYear}}<tr><th>{{$.L.year}}</th><td>{{.ModelYear}}{{if not .YearSure}} <span class="muted">({{$.L.probably}})</span>{{end}}</td></tr>{{end}}
</table>{{end}}
<h2>{{.L.summary}}</h2>
<div class="sum">
<div>{{.L.units}}<b>{{.Sum.Units}}</b></div>
<div>{{.L.codesN}}<b class="{{if .Sum.Codes}}bad{{else}}ok{{end}}">{{.Sum.Codes}}</b>{{if .Sum.Active}}<span class="muted">{{.Sum.Active}} {{.L.activeN}}</span>{{end}}</div>
{{if .Sum.HasMIL}}<div>{{.L.mil}}<b class="{{if .Sum.MIL}}bad{{else}}ok{{end}}">{{if .Sum.MIL}}{{.L.milOn}}{{else}}{{.L.milOff}}{{end}}</b></div>{{end}}
{{if .Sum.NotReady}}<div>{{.L.notreadyN}}<b class="bad">{{.Sum.NotReady}}</b></div>{{end}}
</div>
{{if .Sum.Unread}}<p class="bad">{{.Sum.Unread}} {{.L.unread}}</p>{{end}}
{{if .Findings}}<h2>{{.L.together}}</h2>
{{range .Findings}}<div class="hint"><b>{{tr .Title}}</b> <span class="code muted">{{join .Codes}}</span><p>{{tr .Text}}</p>
{{if .Checks}}<p class="muted">{{$.L.checks}}:</p><ol>{{range .Checks}}<li>{{tr .}}</li>{{end}}</ol>{{end}}</div>{{end}}{{end}}
{{range .ECUs}}
<h2>{{$.L.unit}}: {{if .Desc.Role}}{{tr .Desc.Role}} — {{end}}{{.Desc.Name}}</h2>
<p class="muted">{{$.L.protocol}}: {{.Desc.Protocol}}{{if .Desc.Address}} · {{.Desc.Address}}{{end}}{{if .HasMIL}} · {{$.L.mil}}: <span class="{{if .MIL}}bad{{else}}ok{{end}}">{{if .MIL}}{{$.L.milOn}}{{else}}{{$.L.milOff}}{{end}}</span>{{end}}</p>
{{if .Items}}<h3>{{$.L.ident}}</h3><table>{{range .Items}}<tr><th>{{tr .Name}}</th><td>{{.Value}}</td></tr>{{end}}</table>{{end}}
<h3>{{$.L.codes}}</h3>
{{if .CodesErr}}<p class="bad">{{.CodesErr}}</p>{{else if not .Codes}}<p class="ok">{{$.L.none}}</p>{{else}}
<table><tr><th>{{$.L.code}}</th><th>{{$.L.desc}}</th><th>{{$.L.status}}</th></tr>
{{range .Codes}}<tr><td class="code">{{.Code}}</td><td>{{tr .Desc}}{{if .Detail}}<br><span class="muted">{{tr .Detail}}</span>{{end}}</td>
<td>{{range .Flags}}<span class="flag">{{flag .}}</span>{{end}}</td></tr>{{end}}</table>{{end}}
{{if .Freeze}}<h3>{{$.L.freeze}}</h3><table>{{range .Freeze}}<tr><td>{{.Name}}</td><td class="num">{{.Value}} {{.Unit}}</td></tr>{{end}}</table>{{end}}
{{if .Hints}}<h3>{{$.L.whatcheck}}</h3>
{{range .Hints}}<div class="hint"><b>{{tr .Title}}</b>{{if eq .Severity "stop"}} <span class="bad">— {{$.L.stop}}</span>{{end}}
<p>{{tr .What}}</p><p class="muted">{{$.L.causes}}:</p><ul>{{range .Causes}}<li>{{tr .}}</li>{{end}}</ul>
<p class="muted">{{$.L.checks}}:</p><ol>{{range .Checks}}<li>{{tr .}}</li>{{end}}</ol></div>{{end}}
<p class="muted">{{$.L.hintnote}}</p>{{end}}
{{if .Monitors}}<h3>{{$.L.readiness}}</h3><table>{{range .Monitors}}<tr><td>{{tr .Name}}</td><td class="{{if .Complete}}ok{{else}}bad{{end}}">{{if .Complete}}{{$.L.ready}}{{else}}{{$.L.notready}}{{end}}</td></tr>{{end}}</table>{{end}}
{{if .Values}}<h3>{{$.L.values}}</h3><table>{{range .Values}}<tr><td>{{.Name}}</td><td class="num">{{.Value}} {{.Unit}}</td></tr>{{end}}</table>{{end}}
{{end}}
<p class="muted">{{.L.footer}} {{.Version}}</p>
</body></html>`

var reportTmpl = template.Must(template.New("report").Funcs(template.FuncMap{
	"tr":   func(t i18n.Text) string { return "" },
	"flag": func(string) string { return "" },
	"join": func(s []string) string { return strings.Join(s, ", ") },
}).Parse(reportHTML))

// vinPattern: a VIN in an identification line (OBD 09 02, J1939, UDS F190).
var vinPattern = regexp.MustCompile(`^[0-9A-HJ-NPR-Z]{17}$`)

// reportVehicle decodes the first valid VIN the control units gave.
func reportVehicle(ecus []reportECU) *vin.Info {
	for _, e := range ecus {
		if v := vinFromItems(e.Items); v != "" {
			info := vin.Decode(v)
			return &info
		}
	}
	return nil
}

// unitsRu are the Russian unit symbols (as unitsRu in i18n.js).
var unitsRu = map[string]string{
	"rpm": "об/мин", "kg/h": "кг/ч", "km/h": "км/ч", "l/100km": "л/100 км", "l/h": "л/ч", "mg/cycle": "мг/цикл",
	"ms": "мс", "s": "с", "h": "ч", "steps": "шаг", "V": "В", "A": "А", "mA": "мА", "kPa": "кПа", "Pa": "Па", "bar": "бар",
	"km": "км", "km/l": "км/л", "l": "л", "g/s": "г/с", "Nm": "Н·м", "mph": "миль/ч", "mi": "миль", "gal/h": "гал/ч",
	"mV": "мВ", "Ω": "Ом", "kΩ": "кОм", "mΩ": "мОм", "Hz": "Гц", "mHz": "мГц", "kHz": "кГц", "g": "г", "mg": "мг", "min": "мин",
	"µs": "мкс", "µA": "мкА", "mm²": "мм²", "Pa/s": "Па/с", "mV/ms": "мВ/мс", "mV/s": "мВ/с", "in": "дюйм", "gal": "гал",
}

// unitName is a unit symbol in the report language.
func unitName(u, lang string) string {
	if r, ok := unitsRu[u]; ok && lang == "ru" {
		return r
	}
	return u
}

// valueText is a reading as the report shows it: the text the unit
// gave (in the report language when it has one), on/off for switches,
// else the number.
func valueText(v ecu.Value, p ecu.Param, lang string, labels map[string]string) string {
	switch {
	case len(v.L) > 0:
		return v.L.Get(lang)
	case v.Text != "":
		return v.Text
	case p.Kind == "bool":
		if v.V != 0 {
			return labels["on"]
		}
		return labels["off"]
	}
	return formatNumber(v.V, p.Digits)
}

func (s *Server) apiReport(w http.ResponseWriter, r *http.Request) {
	lang := r.URL.Query().Get("lang")
	if lang != "ru" {
		lang = "en"
	}
	labels := reportLabels[lang]
	sess := s.mgr.session()
	if sess == nil {
		writeError(w, http.StatusConflict, errNotConnected)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	var ecus []reportECU
	var sum reportSummary
	var allCodes []string
	for _, e := range sess.ECUs() {
		h := e.Handler()
		re := reportECU{Desc: h.Describe()}
		re.Items, _ = h.Identify(ctx)
		params := h.Params()
		index := ecu.ParamIndex(params)
		if codes, err := h.ReadDTC(ctx); err != nil {
			re.CodesErr = err.Error()
			sum.Unread++
		} else {
			re.Codes = codes
			seen := map[string]bool{}
			for i := range codes {
				allCodes = append(allCodes, codes[i].Code)
				sum.Codes++
				if slices.Contains(codes[i].Flags, dtc.FlagActive) {
					sum.Active++
				}
				id := repair.Match(codes[i].Code, codes[i].Desc)
				codes[i].Hint = id
				if !seen[id] {
					seen[id] = true
					if hint := repair.Get(id); hint != nil {
						re.Hints = append(re.Hints, hint)
					}
				}
			}
			if ff, ok := h.(ecu.FreezeFrameReader); ok && len(codes) > 0 {
				if vals, err := ff.FreezeFrame(ctx); err == nil {
					for _, v := range vals {
						if !v.OK && v.Text == "" {
							continue
						}
						p, known := index[v.ID]
						name := v.ID
						switch {
						case v.ID == "freeze.dtc":
							name = labels["code"]
						case known:
							name = p.Name.Get(lang)
						}
						re.Freeze = append(re.Freeze, reportValue{Name: name, Value: valueText(v, p, lang, labels), Unit: unitName(p.Unit, lang)})
					}
				}
			}
		}
		if rr, ok := h.(ecu.ReadinessReader); ok {
			if mil, _, mons, err := rr.Readiness(ctx); err == nil {
				re.HasMIL, re.MIL, re.Monitors = true, mil, mons
				sum.HasMIL = true
				sum.MIL = sum.MIL || mil
				for _, m := range mons {
					if !m.Complete {
						sum.NotReady++
					}
				}
			}
		}
		var ids []string
		for _, p := range params {
			if p.Kind != "text" && len(ids) < 32 {
				ids = append(ids, p.ID)
			}
		}
		if len(ids) > 0 {
			if vals, err := h.Read(ctx, ids); err == nil {
				for _, v := range vals {
					if !v.OK {
						continue
					}
					p := index[v.ID]
					re.Values = append(re.Values, reportValue{Name: p.Name.Get(lang), Value: valueText(v, p, lang, labels), Unit: unitName(p.Unit, lang)})
				}
			}
		}
		ecus = append(ecus, re)
		sum.Units++
	}
	t, err := reportTmpl.Clone()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	t.Funcs(template.FuncMap{
		"tr":   func(t i18n.Text) string { return t.Get(lang) },
		"flag": func(f string) string { return dtc.FlagNames[f].Get(lang) },
	})
	data := map[string]any{"Lang": lang, "L": labels, "Date": time.Now().Format("2006-01-02 15:04"),
		"Adapter": sess.Adapter, "Version": version.Name + " " + version.Version, "ECUs": ecus,
		"Sum": sum, "Vehicle": reportVehicle(ecus), "Findings": repair.Correlate(allCodes)}
	path := filepath.Join(settings.Sub("reports"), "report-"+time.Now().Format("20060102-150405")+".html")
	if f, err := os.Create(path); err == nil {
		_ = t.Execute(f, data)
		f.Close()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'")
	_ = t.Execute(w, data)
}

func formatNumber(v float64, digits int) string {
	if digits < 0 {
		digits = 0
	}
	return trimZeros(strconvFormat(v, digits))
}
