package repair

import (
	"sort"
	"strconv"
	"strings"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// Codes are read one by one, but faults often show up as a group: both
// banks lean, five sensors low at once, three units missing from the
// network. Correlate looks at all the codes of a car together and says
// what the group points to, so that the common cause is checked before
// the parts each code names on its own.

// Finding is what several codes together point to.
type Finding struct {
	ID     string      `json:"id"`
	Title  i18n.Text   `json:"title"`
	Text   i18n.Text   `json:"text"`
	Checks []i18n.Text `json:"checks,omitempty"`
	Codes  []string    `json:"codes"` // the codes the finding is based on
}

// rule finds the codes it is about; it fires when it returns any.
type rule struct {
	id     string
	title  i18n.Text
	text   i18n.Text
	checks []i18n.Text
	match  func(set codeSet) []string
}

// codeSet holds the codes of a car, upper case, without failure type
// suffixes ("P0301-00" -> "P0301").
type codeSet map[string]bool

func newCodeSet(codes []string) codeSet {
	s := codeSet{}
	for _, c := range codes {
		c = strings.ToUpper(strings.TrimSpace(c))
		if i := strings.IndexAny(c, "-: "); i > 0 {
			c = c[:i]
		}
		if c != "" {
			s[c] = true
		}
	}
	return s
}

// num is the number of an SAE code of the given letter ("P0171" -> 0x0171).
func num(code string, letter byte) (int, bool) {
	if len(code) != 5 || code[0] != letter {
		return 0, false
	}
	n, err := strconv.ParseUint(code[1:], 16, 16)
	return int(n), err == nil
}

// any returns the codes of the set that are in list.
func (s codeSet) any(list ...string) []string {
	var out []string
	for _, c := range list {
		if s[c] {
			out = append(out, c)
		}
	}
	return out
}

// where returns the codes of a letter whose number satisfies f.
func (s codeSet) where(letter byte, f func(n int) bool) []string {
	var out []string
	for c := range s {
		if n, ok := num(c, letter); ok && f(n) {
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

func both(a, b []string) []string {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	return append(append([]string(nil), a...), b...)
}

func atLeast(n int, codes []string) []string {
	if len(codes) < n {
		return nil
	}
	return codes
}

func tx(en, ru string) i18n.Text { return i18n.T(en, ru) }

var misfireCyl = func(n int) bool { return n >= 0x0301 && n <= 0x0312 }

var rules = []rule{
	{
		id:    "lean-both",
		title: tx("Both banks lean", "Бедная смесь в обоих рядах"),
		text: tx("A cause that makes both banks lean is shared by the whole engine: air that passes the air flow meter unmeasured (a vacuum hose, the PCV valve, the intake boot), low fuel pressure, or an air flow meter that reads too little. A single injector cannot make both banks lean.",
			"Причина, которая обедняет оба ряда, общая для всего двигателя: воздух, прошедший мимо расходомера (вакуумный шланг, клапан вентиляции картера, гофра впуска), низкое давление топлива или расходомер, занижающий показания. Одна форсунка не может обеднить оба ряда."),
		checks: []i18n.Text{
			tx("Compare the fuel trims at idle and at 2500 rpm (the Checks page): a leak shows at idle and fades at speed, a fuel delivery fault grows with load.", "Сравните топливные коррекции на холостом ходу и на 2500 об/мин (страница «Проверки»): подсос виден на холостом и уходит на оборотах, недостаток топлива растёт с нагрузкой."),
			tx("Listen for hissing and smoke-test the intake; check the PCV valve and the oil filler cap seal.", "Послушайте шипение и проверьте впуск дымогенератором; проверьте клапан вентиляции картера и уплотнение крышки маслозаливной горловины."),
			tx("Measure the fuel pressure against the specification, at idle and under load.", "Измерьте давление топлива и сравните с нормой — на холостом ходу и под нагрузкой."),
		},
		match: func(s codeSet) []string { return both(s.any("P0171"), s.any("P0174")) },
	},
	{
		id:    "rich-both",
		title: tx("Both banks rich", "Богатая смесь в обоих рядах"),
		text: tx("Both banks rich point to a common cause: fuel pressure too high (the regulator), leaking injectors, an air flow meter that reads too much, a purge valve stuck open, or a coolant temperature sensor that reads a cold engine.",
			"Богатая смесь в обоих рядах указывает на общую причину: высокое давление топлива (регулятор), подтекающие форсунки, расходомер с завышенными показаниями, заклинивший открытым клапан продувки адсорбера или датчик температуры, показывающий холодный двигатель."),
		checks: []i18n.Text{
			tx("Check the coolant temperature reading of a warm engine (80–105 °C).", "Проверьте показания температуры прогретого двигателя (80–105 °C)."),
			tx("Pinch the purge valve hose: if the trims return toward zero, the valve leaks.", "Пережмите шланг клапана продувки: если коррекции вернулись к нулю — клапан пропускает."),
			tx("Measure the fuel pressure and whether it holds after the engine stops.", "Измерьте давление топлива и проверьте, держится ли оно после остановки двигателя."),
		},
		match: func(s codeSet) []string { return both(s.any("P0172"), s.any("P0175")) },
	},
	{
		id:    "lean-misfire",
		title: tx("Misfires together with a lean mixture", "Пропуски воспламенения вместе с бедной смесью"),
		text: tx("A lean mixture burns badly and misfires. Find the cause of the lean mixture first; new plugs or coils will not cure misfires that come from it.",
			"Бедная смесь плохо горит и даёт пропуски. Сначала найдите причину обеднения: новые свечи или катушки не вылечат пропуски, которые идут от неё."),
		match: func(s codeSet) []string {
			return both(s.any("P0171", "P0174"), append(s.any("P0300"), s.where('P', misfireCyl)...))
		},
	},
	{
		id:    "misfire-pair",
		title: tx("Misfires in cylinders that share an ignition coil", "Пропуски в цилиндрах с общей катушкой зажигания"),
		text: tx("On four-cylinder engines with a double coil (wasted spark) cylinders 1 and 4, and 2 and 3, fire from the same coil or module. Misfires in such a pair point to that coil, its high-tension leads or its driver, not to two plugs.",
			"На четырёхцилиндровых двигателях с двухвыводными катушками цилиндры 1 и 4, а также 2 и 3 работают от одной катушки или модуля. Пропуски в такой паре указывают на эту катушку, её провода или выходной каскад, а не на две свечи."),
		checks: []i18n.Text{
			tx("Check the coil of the pair: its resistance, cracks and tracking marks, and its high-tension leads.", "Проверьте катушку пары: сопротивление обмоток, трещины и следы пробоя, высоковольтные провода."),
		},
		match: func(s codeSet) []string {
			if len(s.where('P', func(n int) bool { return n >= 0x0305 && n <= 0x0312 })) > 0 {
				return nil // more than four cylinders: no fixed pairs
			}
			if p := s.any("P0301", "P0304"); len(p) == 2 {
				return p
			}
			if p := s.any("P0302", "P0303"); len(p) == 2 {
				return p
			}
			return nil
		},
	},
	{
		id:    "ref5v",
		title: tx("Several 5-volt sensors read low at once", "Сразу несколько датчиков на 5 В показывают низкий уровень"),
		text: tx("Pressure and position sensors share the 5-volt reference of the control unit. When several of them read low together, the reference is pulled down: one sensor or its wiring is shorted to ground, and it takes the others with it.",
			"Датчики давления и положения питаются от общего опорного напряжения 5 В блока управления. Когда несколько из них одновременно показывают низкий уровень, опорное напряжение просажено: один датчик или его провод замкнут на массу и тянет за собой остальные."),
		checks: []i18n.Text{
			tx("Measure the 5 V reference at a sensor connector with the ignition on.", "Измерьте опорное напряжение 5 В на разъёме датчика при включённом зажигании."),
			tx("Unplug the sensors one at a time: the one whose removal brings the voltage back to 5 V is the culprit (or its wiring).", "Отключайте датчики по одному: тот, после отключения которого напряжение вернулось к 5 В, и есть виновник (или его проводка)."),
		},
		match: func(s codeSet) []string {
			ref := s.any("P0641", "P0642", "P0651", "P0652", "P0697", "P0698", "P06A3", "P06A4")
			low := s.any("P0107", "P0122", "P0222", "P0192", "P0237", "P0452", "P0472", "P0522", "P0532", "P2122", "P2127")
			if len(ref) > 0 && len(low) > 0 {
				return append(ref, low...)
			}
			return atLeast(2, low)
		},
	},
	{
		id:    "network",
		title: tx("Several control units lost from the network", "Сразу несколько блоков пропали из сети"),
		text: tx("When several units are missing at once, the cause is usually shared: the CAN wiring (a broken or shorted pair, a bad terminating resistor), one unit that holds the bus down, or a fuse, supply or ground that feeds them all.",
			"Когда пропадают сразу несколько блоков, причина обычно общая: проводка шины CAN (обрыв или замыкание пары, неисправный терминатор), один блок, который «кладёт» шину, или предохранитель, питание либо масса, общие для них."),
		checks: []i18n.Text{
			tx("With the battery disconnected, measure between CAN-H and CAN-L at the diagnostic socket (pins 6 and 14): about 60 Ω is right, 120 Ω means one terminating resistor is lost, near 0 Ω a short.", "При отключённом аккумуляторе измерьте сопротивление между CAN-H и CAN-L на диагностическом разъёме (контакты 6 и 14): около 60 Ом — норма, 120 Ом — потерян один терминатор, около 0 Ом — замыкание."),
			tx("Check the fuses and grounds of the units named in the codes.", "Проверьте предохранители и массы блоков, названных в кодах."),
			tx("Unplug units one at a time to find one that pulls the bus down.", "Отключайте блоки по одному, чтобы найти тот, что «кладёт» шину."),
		},
		match: func(s codeSet) []string {
			return atLeast(2, s.where('U', func(n int) bool { return n >= 0x0100 && n <= 0x02FF }))
		},
	},
	{
		id:    "voltage",
		title: tx("Codes stored with a wrong supply voltage", "Коды записаны при неправильном напряжении питания"),
		text: tx("The control unit saw a supply voltage out of range. Sensors and outputs misbehave then, and many codes stored at the same time are consequences, not faults. Repair the battery or the charging first, clear the codes and read again.",
			"Блок видел напряжение питания вне нормы. В это время датчики и исполнительные механизмы работают неправильно, и многие коды, записанные одновременно, — следствие, а не неисправность. Сначала исправьте аккумулятор или зарядку, сотрите коды и прочитайте заново."),
		checks: []i18n.Text{
			tx("Run the battery check on the Checks page: 12.4–12.7 V with the engine off, 13.5–14.7 V running.", "Пройдите проверку аккумулятора на странице «Проверки»: 12,4–12,7 В при заглушённом двигателе, 13,5–14,7 В на работающем."),
		},
		match: func(s codeSet) []string {
			v := s.any("P0560", "P0562", "P0563", "U3003")
			if len(v) == 0 || len(s) < 3 {
				return nil
			}
			return v
		},
	},
	{
		id:    "cat-o2",
		title: tx("Catalyst code together with oxygen sensor codes", "Код нейтрализатора вместе с кодами датчиков кислорода"),
		text: tx("The catalyst is judged by the oxygen sensors. While a sensor itself is faulty, the catalyst verdict cannot be trusted: repair the sensor codes first, drive, and see whether the catalyst code returns.",
			"Нейтрализатор оценивается по датчикам кислорода. Пока неисправен сам датчик, вердикту о нейтрализаторе верить нельзя: сначала устраните коды датчиков, проездите и посмотрите, вернётся ли код нейтрализатора."),
		match: func(s codeSet) []string {
			return both(s.any("P0420", "P0430"), s.where('P', func(n int) bool { return n >= 0x0130 && n <= 0x0167 }))
		},
	},
	{
		id:    "cat-misfire",
		title: tx("Catalyst code together with misfires", "Код нейтрализатора вместе с пропусками воспламенения"),
		text: tx("Unburnt fuel from misfires burns in the catalyst and overheats it. Repair the misfire first, or a new catalyst will fail too.",
			"Несгоревшее при пропусках топливо догорает в нейтрализаторе и перегревает его. Сначала устраните пропуски, иначе и новый нейтрализатор выйдет из строя."),
		match: func(s codeSet) []string {
			return both(s.any("P0420", "P0430"), append(s.any("P0300"), s.where('P', misfireCyl)...))
		},
	},
	{
		id:    "timing",
		title: tx("Crankshaft and camshaft signals disagree", "Сигналы коленчатого и распределительного валов не согласуются"),
		text: tx("Crankshaft and camshaft codes together, or a correlation code, point to the valve timing itself: a stretched chain, a belt that jumped a tooth, a worn variable timing actuator, or oil that is low or too old for the timing system.",
			"Коды коленчатого и распределительного валов вместе или код их рассогласования указывают на сами фазы газораспределения: растянутая цепь, ремень, перескочивший на зуб, изношенный фазовращатель или мало масла (либо оно слишком старое) для системы фаз."),
		checks: []i18n.Text{
			tx("Check the oil level and condition first.", "Сначала проверьте уровень и состояние масла."),
			tx("Check the timing marks; on a chain engine listen for rattle at start-up.", "Проверьте метки ГРМ; на двигателе с цепью послушайте стук при пуске."),
		},
		match: func(s codeSet) []string {
			corr := s.where('P', func(n int) bool { return n >= 0x0016 && n <= 0x0019 })
			if len(corr) > 0 {
				return append(corr, s.where('P', func(n int) bool { return (n >= 0x0010 && n <= 0x0015) || (n >= 0x0335 && n <= 0x0349) })...)
			}
			return both(s.where('P', func(n int) bool { return n >= 0x0335 && n <= 0x0339 }), s.where('P', func(n int) bool { return n >= 0x0340 && n <= 0x0349 }))
		},
	},
	{
		id:    "boost-leak",
		title: tx("Low boost together with an air flow code", "Недодув турбины вместе с кодом расходомера"),
		text: tx("Air that leaks out between the turbocharger and the throttle has passed the air flow meter: the meter then disagrees with the expected load and the boost stays low. Look for a split intercooler hose or a loose clamp before suspecting the turbocharger.",
			"Воздух, утекающий между турбиной и дросселем, уже прошёл через расходомер: расходомер не сходится с ожидаемой нагрузкой, а давление наддува остаётся низким. Прежде чем винить турбину, ищите лопнувший патрубок интеркулера или ослабший хомут."),
		match: func(s codeSet) []string {
			return both(s.any("P0299"), s.where('P', func(n int) bool { return n >= 0x0100 && n <= 0x0104 }))
		},
	},
	{
		id:    "wheel-speed",
		title: tx("Several wheel speed sensors at once", "Сразу несколько датчиков скорости колёс"),
		text: tx("Four sensors rarely fail together. Codes for several wheels point to what they share: the supply or ground of the ABS unit, its connector, or a wheel bearing change with the wrong magnetic ring.",
			"Четыре датчика редко выходят из строя одновременно. Коды по нескольким колёсам указывают на общее: питание или массу блока АБС, его разъём или замену ступичного подшипника с неправильным магнитным кольцом."),
		match: func(s codeSet) []string {
			return atLeast(2, s.any("C0031", "C0034", "C0037", "C003A", "C0035", "C0040", "C0045", "C0050"))
		},
	},
	{
		id:    "evap-cap",
		title: tx("Evaporative system leak", "Утечка в системе улавливания паров топлива"),
		text: tx("Large and small leak codes together are most often the fuel filler cap: it is not tight, its seal is cracked, or it is not the original type. Check it before the purge and vent valves.",
			"Коды большой и малой утечки вместе чаще всего означают крышку топливного бака: она не закручена, её уплотнитель треснул или она неоригинальная. Проверьте её раньше клапанов продувки и вентиляции."),
		match: func(s codeSet) []string {
			return atLeast(2, s.any("P0440", "P0442", "P0455", "P0456", "P0457"))
		},
	},
}

// Correlate returns what the codes point to together. codes are SAE
// codes as shown ("P0171"); others are ignored by the rules.
func Correlate(codes []string) []Finding {
	set := newCodeSet(codes)
	var out []Finding
	for _, r := range rules {
		hit := r.match(set)
		if len(hit) == 0 {
			continue
		}
		seen := map[string]bool{}
		var uniq []string
		for _, c := range hit {
			if !seen[c] {
				seen[c] = true
				uniq = append(uniq, c)
			}
		}
		sort.Strings(uniq)
		out = append(out, Finding{ID: r.id, Title: r.title, Text: r.text, Checks: r.checks, Codes: uniq})
	}
	return out
}
