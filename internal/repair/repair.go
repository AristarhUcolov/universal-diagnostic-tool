// Package repair holds the "what to check" advice shown next to trouble
// codes: what the part does, the usual symptoms and causes, and the
// order in which to check them, in English and Russian. The advice is
// general on purpose; the repair manual of the car has the final word.
//
// A code is matched to advice by its SAE number range (P0130-P0167 are
// oxygen sensors and so on) or, for manufacturer codes such as the
// three-digit Микас codes, by keywords in its description. Body and
// chassis codes that match nothing else get the general advice for the
// body or the chassis.
package repair

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// Hint is the advice for one component or fault.
type Hint struct {
	ID string `json:"id"`
	// Severity: "stop" (do not keep driving), "soon" (repair soon),
	// "info" (can wait).
	Severity string      `json:"severity"`
	Title    i18n.Text   `json:"title"`
	What     i18n.Text   `json:"what"`
	Symptoms i18n.Text   `json:"symptoms"`
	Causes   []i18n.Text `json:"causes"`
	Checks   []i18n.Text `json:"checks"`
}

//go:embed hints.json
var hintsJSON []byte

var (
	once  sync.Once
	hints []*Hint
	byID  map[string]*Hint
)

func load() {
	once.Do(func() {
		if err := json.Unmarshal(hintsJSON, &hints); err != nil {
			panic("repair: hints.json: " + err.Error())
		}
		byID = map[string]*Hint{}
		for _, h := range hints {
			byID[h.ID] = h
		}
	})
}

// All returns every hint in file order.
func All() []*Hint {
	load()
	return hints
}

// Get returns a hint by id (nil when unknown).
func Get(id string) *Hint {
	load()
	return byID[id]
}

// saeRanges maps SAE code numbers to advice: the letter of the code and
// the four hex digits after it ("P0130" is 'P', 0x0130). Only the ranges
// SAE J2012 defines are listed (P0, P2, P34, B0, C0); manufacturer codes
// go to the keywords. The first match wins, so single codes come before
// the range around them.
var saeRanges = []struct {
	letter byte
	lo, hi int
	id     string
}{
	// P00xx-P02xx: fuel and air metering.
	{'P', 0x0001, 0x0007, "fuelpressure"}, // fuel volume regulator, fuel shutoff valve
	{'P', 0x0008, 0x0029, "vvt"},          // engine position, camshaft actuators, crank/cam correlation
	{'P', 0x0030, 0x0032, "o2heater"},
	{'P', 0x0033, 0x0035, "turbo"}, // turbocharger bypass valve
	{'P', 0x0036, 0x0038, "o2heater"},
	{'P', 0x0039, 0x0039, "turbo"},
	{'P', 0x0040, 0x0041, "o2"}, // oxygen sensor signals swapped
	{'P', 0x0042, 0x0044, "o2heater"},
	{'P', 0x0045, 0x0049, "turbo"}, // boost control, turbine overspeed
	{'P', 0x0050, 0x0064, "o2heater"},
	{'P', 0x0065, 0x0067, "injector"}, // air assisted injector
	{'P', 0x0068, 0x0068, "maf"},
	{'P', 0x0069, 0x0069, "map"},
	{'P', 0x0070, 0x0074, "iat"},          // ambient air temperature
	{'P', 0x0075, 0x0086, "vvt"},          // intake/exhaust valve control solenoids
	{'P', 0x0087, 0x0094, "fuelpressure"}, // rail pressure, regulator, fuel leak
	{'P', 0x0095, 0x0099, "iat"},
	{'P', 0x0100, 0x0104, "maf"},
	{'P', 0x0105, 0x0109, "map"},
	{'P', 0x0110, 0x0114, "iat"},
	{'P', 0x0115, 0x0119, "ect"},
	{'P', 0x0120, 0x0124, "tps"},
	{'P', 0x0125, 0x0126, "thermostat"},
	{'P', 0x0127, 0x0127, "iat"},
	{'P', 0x0128, 0x0128, "thermostat"},
	{'P', 0x0129, 0x0129, "map"}, // barometric pressure
	{'P', 0x0135, 0x0135, "o2heater"},
	{'P', 0x0141, 0x0141, "o2heater"},
	{'P', 0x0147, 0x0147, "o2heater"},
	{'P', 0x0155, 0x0155, "o2heater"},
	{'P', 0x0161, 0x0161, "o2heater"},
	{'P', 0x0167, 0x0167, "o2heater"},
	{'P', 0x0130, 0x0147, "o2"},
	{'P', 0x0148, 0x0149, "fuelpressure"}, // fuel delivery and timing error
	{'P', 0x0150, 0x0167, "o2"},
	{'P', 0x0168, 0x0169, "fueltemp"},
	{'P', 0x0170, 0x0170, "fueltrim"},
	{'P', 0x0171, 0x0171, "lean"},
	{'P', 0x0172, 0x0172, "rich"},
	{'P', 0x0173, 0x0173, "fueltrim"},
	{'P', 0x0174, 0x0174, "lean"},
	{'P', 0x0175, 0x0175, "rich"},
	{'P', 0x0176, 0x0189, "fueltemp"},     // fuel composition and temperature sensors
	{'P', 0x0190, 0x0194, "fuelpressure"}, // rail pressure sensor
	{'P', 0x0195, 0x0199, "oillevel"},     // oil temperature sensor
	{'P', 0x0200, 0x0214, "injector"},
	{'P', 0x0215, 0x0216, "fuelpressure"}, // engine shutoff solenoid, injection timing
	{'P', 0x0217, 0x0217, "overheat"},
	{'P', 0x0218, 0x0218, "transmission"},
	{'P', 0x0220, 0x0229, "tps"},
	{'P', 0x0230, 0x0233, "fuelpump"},
	{'P', 0x0234, 0x0250, "turbo"},
	{'P', 0x0251, 0x0260, "fuelpressure"}, // injection pump fuel metering
	{'P', 0x0261, 0x0296, "injector"},     // injector circuits, cylinder contribution
	{'P', 0x0298, 0x0298, "overheat"},     // engine oil over temperature
	{'P', 0x0299, 0x0299, "turbo"},
	// P03xx: ignition and misfire.
	{'P', 0x0300, 0x0314, "misfire"},
	{'P', 0x0315, 0x0315, "ckp"},
	{'P', 0x0316, 0x0316, "misfire"},
	{'P', 0x0317, 0x0319, "roughroad"},
	{'P', 0x0320, 0x0323, "ckp"}, // engine speed input
	{'P', 0x0324, 0x0334, "knock"},
	{'P', 0x0335, 0x0339, "ckp"},
	{'P', 0x0340, 0x0349, "cmp"},
	{'P', 0x0350, 0x0362, "coil"},
	{'P', 0x0363, 0x0363, "misfire"},
	{'P', 0x0365, 0x0369, "cmp"},
	{'P', 0x0370, 0x0379, "ckp"}, // timing reference signal
	{'P', 0x0380, 0x0384, "glowplug"},
	{'P', 0x0385, 0x0389, "ckp"},
	{'P', 0x0390, 0x0394, "cmp"},
	// P04xx: emission controls.
	{'P', 0x0400, 0x0409, "egr"},
	{'P', 0x0410, 0x0419, "secair"},
	{'P', 0x0420, 0x0439, "catalyst"},
	{'P', 0x0440, 0x0459, "evap"},
	{'P', 0x0460, 0x0464, "fuellevel"},
	{'P', 0x0465, 0x0469, "evap"},
	{'P', 0x0470, 0x0479, "dpf"}, // exhaust pressure sensor and valve
	{'P', 0x0480, 0x0485, "fan"},
	{'P', 0x0486, 0x0490, "egr"},
	{'P', 0x0491, 0x0492, "secair"},
	{'P', 0x0493, 0x0495, "fan"},
	{'P', 0x0496, 0x0499, "evap"},
	// P05xx: speed, idle and auxiliary inputs.
	{'P', 0x0500, 0x0503, "vss"},
	{'P', 0x0504, 0x0504, "brakeswitch"},
	{'P', 0x0505, 0x0509, "iac"},
	{'P', 0x0510, 0x0510, "tps"},
	{'P', 0x0511, 0x0511, "iac"},
	{'P', 0x0512, 0x0512, "switch"}, // starter request
	{'P', 0x0513, 0x0513, "immo"},
	{'P', 0x0514, 0x0517, "voltage"}, // battery temperature sensor
	{'P', 0x0518, 0x0519, "iac"},
	{'P', 0x0520, 0x0524, "oilpressure"},
	{'P', 0x0525, 0x0525, "cruise"},
	{'P', 0x0526, 0x0529, "fan"},
	{'P', 0x0530, 0x0539, "aircon"},
	{'P', 0x0540, 0x0543, "glowplug"}, // intake air heater
	{'P', 0x0544, 0x0549, "dpf"},      // exhaust gas temperature sensors
	{'P', 0x0550, 0x0554, "steering"},
	{'P', 0x0555, 0x0559, "vacuum"}, // brake booster pressure sensor
	{'P', 0x0560, 0x0563, "voltage"},
	{'P', 0x0571, 0x0573, "brakeswitch"},
	{'P', 0x0564, 0x0596, "cruise"},
	{'P', 0x0597, 0x0599, "coolant"}, // thermostat heater
	// P06xx: control module and outputs.
	{'P', 0x0600, 0x0600, "network"},
	{'P', 0x0601, 0x0610, "ecu"},
	{'P', 0x0611, 0x0612, "injector"},
	{'P', 0x0613, 0x0614, "ecu"},
	{'P', 0x0615, 0x0617, "outputcircuit"}, // starter relay
	{'P', 0x0618, 0x0619, "ecu"},
	{'P', 0x0620, 0x0623, "charging"},
	{'P', 0x0624, 0x0624, "outputcircuit"}, // fuel cap lamp
	{'P', 0x0625, 0x0626, "charging"},
	{'P', 0x0627, 0x0629, "fuelpump"},
	{'P', 0x0630, 0x0632, "ecu"},
	{'P', 0x0633, 0x0633, "immo"},
	{'P', 0x0634, 0x0634, "ecu"},
	{'P', 0x0635, 0x0637, "steering"},
	{'P', 0x0638, 0x0639, "ethrottle"},
	{'P', 0x0640, 0x0640, "glowplug"},
	{'P', 0x0641, 0x0643, "ref5v"},
	{'P', 0x0644, 0x0644, "network"},
	{'P', 0x0645, 0x0647, "aircon"},
	{'P', 0x0648, 0x0648, "immo"},
	{'P', 0x0649, 0x0649, "cruise"},
	{'P', 0x0650, 0x0650, "mil"},
	{'P', 0x0651, 0x0653, "ref5v"},
	{'P', 0x0654, 0x0655, "outputcircuit"}, // rpm output, engine hot lamp
	{'P', 0x0656, 0x0656, "fuellevel"},
	{'P', 0x0657, 0x0659, "voltage"}, // actuator supply
	{'P', 0x0660, 0x0665, "flaps"},   // intake manifold tuning valve
	{'P', 0x0666, 0x0669, "ecu"},
	{'P', 0x0670, 0x0684, "glowplug"},
	{'P', 0x0685, 0x0690, "outputcircuit"}, // main relay
	{'P', 0x0691, 0x0696, "fan"},
	{'P', 0x0697, 0x0699, "ref5v"},
	{'P', 0x06A3, 0x06A9, "ref5v"},
	// P07xx-P09xx: transmission.
	{'P', 0x0703, 0x0703, "brakeswitch"},
	{'P', 0x0704, 0x0704, "switch"}, // clutch switch
	{'P', 0x0719, 0x0719, "brakeswitch"},
	{'P', 0x0724, 0x0724, "brakeswitch"},
	{'P', 0x0830, 0x0835, "switch"}, // clutch pedal switch
	{'P', 0x0856, 0x0859, "abs"},    // traction control input
	{'P', 0x0860, 0x0866, "network"},
	{'P', 0x0700, 0x0999, "transmission"},
	// P0Axx-P0Cxx: hybrid and electric propulsion.
	{'P', 0x0A00, 0x0CFF, "hybrid"},
	// P20xx-P2Fxx.
	{'P', 0x2000, 0x2001, "catalyst"}, // NOx adsorber
	{'P', 0x2002, 0x2003, "dpf"},
	{'P', 0x2004, 0x2023, "flaps"}, // intake manifold runner control
	{'P', 0x2024, 0x2028, "evap"},
	{'P', 0x2031, 0x2036, "dpf"},
	{'P', 0x2037, 0x2064, "scr"}, // reductant (AdBlue)
	{'P', 0x2065, 0x2069, "fuellevel"},
	{'P', 0x206E, 0x2071, "flaps"},
	{'P', 0x2072, 0x2072, "ethrottle"},
	{'P', 0x2073, 0x2074, "maf"},
	{'P', 0x2075, 0x207E, "flaps"},
	{'P', 0x2080, 0x2087, "dpf"},
	{'P', 0x2088, 0x2095, "vvt"},
	{'P', 0x2096, 0x2099, "catalyst"}, // post catalyst fuel trim
	// Common SCR codes the code tables do not list yet: reductant heater
	// coolant valve, reductant heaters A-D, reductant pressure, SCR
	// efficiency, reductant consumption.
	{'P', 0x20B1, 0x20B4, "scr"},
	{'P', 0x20B9, 0x20C8, "scr"},
	{'P', 0x20E8, 0x20E9, "scr"},
	{'P', 0x20EE, 0x20EF, "scr"},
	{'P', 0x20F4, 0x20F4, "scr"},
	{'P', 0x2146, 0x2157, "injector"}, // injector group supply
	{'P', 0x2158, 0x2162, "vss"},
	{'P', 0x2169, 0x2171, "dpf"}, // exhaust pressure regulator
	{'P', 0x213A, 0x213D, "egr"},
	{'P', 0x2141, 0x2145, "egr"},
	{'P', 0x2100, 0x2176, "ethrottle"},
	{'P', 0x2177, 0x2177, "lean"}, // too lean/rich off idle, at idle, at higher load
	{'P', 0x2178, 0x2178, "rich"},
	{'P', 0x2179, 0x2179, "lean"},
	{'P', 0x2180, 0x2180, "rich"},
	{'P', 0x2181, 0x2181, "thermostat"}, // cooling system performance
	{'P', 0x2182, 0x2186, "ect"},
	{'P', 0x2187, 0x2187, "lean"},
	{'P', 0x2188, 0x2188, "rich"},
	{'P', 0x2189, 0x2189, "lean"},
	{'P', 0x2190, 0x2190, "rich"},
	{'P', 0x2191, 0x2191, "lean"},
	{'P', 0x2192, 0x2192, "rich"},
	{'P', 0x2193, 0x2193, "lean"},
	{'P', 0x2194, 0x2194, "rich"},
	{'P', 0x2195, 0x2198, "o2"},
	{'P', 0x2199, 0x2199, "iat"},
	{'P', 0x2200, 0x2225, "nox"},
	{'P', 0x2226, 0x2230, "map"}, // barometric pressure
	{'P', 0x2231, 0x2236, "o2heater"},
	{'P', 0x2237, 0x2256, "o2"},
	{'P', 0x2257, 0x2260, "secair"},
	{'P', 0x2261, 0x2263, "turbo"},
	{'P', 0x2264, 0x2269, "waterinfuel"},
	{'P', 0x2270, 0x2278, "o2"},
	{'P', 0x2279, 0x2279, "lean"}, // intake air leak
	{'P', 0x2280, 0x2281, "maf"},
	{'P', 0x2282, 0x2282, "lean"},
	{'P', 0x2283, 0x2296, "fuelpressure"}, // injector control pressure, regulator 2
	{'P', 0x2297, 0x2298, "o2"},
	{'P', 0x2299, 0x2299, "brakeswitch"},
	{'P', 0x2300, 0x2335, "coil"},
	{'P', 0x2336, 0x2347, "knock"},
	{'P', 0x2400, 0x2412, "evap"}, // leak detection pump, fuel cap sensor
	{'P', 0x2413, 0x2413, "egr"},
	{'P', 0x2414, 0x2417, "o2"},
	{'P', 0x2418, 0x2422, "evap"},
	{'P', 0x2423, 0x2424, "catalyst"},
	{'P', 0x2425, 0x2427, "egr"},
	{'P', 0x2428, 0x242F, "dpf"},
	{'P', 0x2430, 0x2449, "secair"},
	{'P', 0x244A, 0x244C, "dpf"},
	{'P', 0x2450, 0x2451, "evap"},
	{'P', 0x2452, 0x2456, "dpf"},
	{'P', 0x2457, 0x2457, "egr"},
	{'P', 0x2458, 0x2459, "dpf"},
	{'P', 0x245A, 0x245D, "egr"},
	{'P', 0x2463, 0x2463, "dpf"},
	{'P', 0x2500, 0x2504, "charging"},
	{'P', 0x2505, 0x2509, "ecu"},
	{'P', 0x250A, 0x250F, "oillevel"},
	{'P', 0x2510, 0x2511, "outputcircuit"},
	{'P', 0x2512, 0x2514, "airbag"}, // event data recorder request
	{'P', 0x251A, 0x251F, "switch"}, // power take-off (PTO)
	{'P', 0x2515, 0x2524, "aircon"},
	{'P', 0x2525, 0x2529, "vacuum"},
	{'P', 0x252A, 0x252F, "oillevel"},
	{'P', 0x2530, 0x2538, "switch"}, // ignition switch
	{'P', 0x253A, 0x253E, "switch"},
	{'P', 0x253F, 0x253F, "oillevel"},
	{'P', 0x2539, 0x2543, "fuelpressure"}, // low pressure fuel system sensor
	{'P', 0x254A, 0x254F, "switch"},       // PTO speed selector, hood switch
	{'P', 0x2544, 0x2551, "network"},      // torque management request
	{'P', 0x2552, 0x2555, "switch"},       // throttle/fuel inhibit input
	{'P', 0x255A, 0x255E, "switch"},
	{'P', 0x2556, 0x2560, "coolant"},
	{'P', 0x2561, 0x2561, "aircon"},
	{'P', 0x2562, 0x2566, "turbo"},
	{'P', 0x256A, 0x256E, "switch"}, // idle speed selector
	{'P', 0x2567, 0x2577, "catalyst"},
	{'P', 0x257A, 0x257C, "vacuum"},
	{'P', 0x257D, 0x257F, "switch"},
	{'P', 0x2578, 0x2582, "turbo"}, // turbocharger speed sensor
	{'P', 0x2583, 0x2583, "cruise"},
	{'P', 0x2584, 0x2585, "dpf"}, // fuel additive
	{'P', 0x2586, 0x2590, "turbo"},
	{'P', 0x2600, 0x2603, "coolant"},
	{'P', 0x2604, 0x2609, "glowplug"}, // intake air heater
	{'P', 0x260A, 0x260D, "outputcircuit"},
	{'P', 0x260F, 0x260F, "evap"},
	{'P', 0x2610, 0x2610, "ecu"},
	{'P', 0x2611, 0x2613, "aircon"},
	{'P', 0x2614, 0x2616, "cmp"},
	{'P', 0x2617, 0x2619, "ckp"},
	{'P', 0x2620, 0x2622, "tps"},
	{'P', 0x2623, 0x2625, "fuelpressure"},
	{'P', 0x2626, 0x2631, "o2"},
	{'P', 0x2632, 0x2636, "fuelpump"},
	{'P', 0x2637, 0x2644, "network"},
	{'P', 0x2645, 0x2664, "vvt"}, // rocker arm actuators
	{'P', 0x2665, 0x2667, "fuelpressure"},
	{'P', 0x2668, 0x2668, "mil"},
	{'P', 0x266A, 0x266E, "vvt"},
	{'P', 0x2669, 0x2671, "voltage"},
	{'P', 0x2672, 0x2674, "fuelpressure"}, // injection pump timing and calibration
	{'P', 0x2675, 0x2677, "flaps"},        // air cleaner inlet flap
	{'P', 0x267A, 0x267E, "vvt"},
	{'P', 0x2678, 0x2683, "coolant"},
	{'P', 0x2684, 0x2686, "voltage"},
	{'P', 0x2687, 0x2689, "waterinfuel"}, // fuel supply heater
	{'P', 0x2700, 0x28FF, "transmission"},
	{'P', 0x3400, 0x349F, "cyldeact"},
	// B00xx: restraints (airbags, belt pretensioners, crash sensors).
	{'B', 0x0001, 0x00FF, "airbag"},
	// C00xx: brakes, traction and stability control.
	{'C', 0x0021, 0x0022, "vacuum"}, // brake booster
	{'C', 0x0023, 0x0023, "brakeswitch"},
	{'C', 0x0041, 0x0043, "brakeswitch"},
	{'C', 0x0047, 0x0048, "vacuum"},
	{'C', 0x0077, 0x0077, "tpms"},
	{'C', 0x0079, 0x0079, "steering"},
	{'C', 0x0083, 0x0083, "tpms"},
	{'C', 0x0000, 0x00FF, "abs"},
}

// keywords match descriptions of manufacturer codes; the first match
// wins, so the more specific ones come first. Go's \b only knows ASCII
// letters, so Russian words are matched without it.
var keywords = []struct {
	re *regexp.Regexp
	id string
}{
	{regexp.MustCompile(`(?i)самодиагностик|self-diagnos`), "selftest"},
	// "No communication with the immobiliser" is about the immobiliser,
	// "ABS unit: no communication" about the network, not the ABS.
	{regexp.MustCompile(`(?i)иммоб|immobili|электронный ключ|transponder`), "immo"},
	{regexp.MustCompile(`(?i)нет связи|потер\p{L}* связи|ошибк\p{L}* связи|no communication|lost communication|communication error`), "network"},
	// Airbag texts name seats, belts, the steering column and lamps.
	{regexp.MustCompile(`(?i)подушк\p{L}* безопасност|airbag|air bag|\bsrs\b|пиропатрон|преднатяжител|pretensioner|squib|restraint|seat ?belt|рем\p{L}* безопасност|deployment|occupan|спиральн\p{L}* кабел|clock ?spring|event data recorder|регистратор\p{L}* (событий|данных)`), "airbag"},
	// Transmission texts name temperatures, pressures, speed sensors and
	// solenoids that other rules would take.
	{regexp.MustCompile(`(?i)трансмисс|коробк\p{L}* передач|акпп|роботизир|transmission|gearbox|гидротрансформ|torque converter|shift solenoid|соленоид\p{L}* переключ|gear ratio|передаточн|\batf\b|turbine speed|\bshaft speed|input shaft|output shaft|входного вала|выходного вала|раздаточн|transfer case|clutch actuator|привод\p{L}* сцеплени|park/neutral`), "transmission"},
	// Motorcycles: the sensor that stops the engine of a fallen bike.
	{regexp.MustCompile(`(?i)датчик\p{L}* опрокид|tip.?over|bank angle|vehicle.down`), "tipover"},
	{regexp.MustCompile(`(?i)гибрид|hybrid|тягов\p{L}* (батаре|аккумулятор)|traction battery|high.voltage (battery|system)|высоковольтн\p{L}* (батаре|систем)|inverter|инвертор`), "hybrid"},
	{regexp.MustCompile(`(?i)перегрев|overheat|over temperature`), "overheat"},
	{regexp.MustCompile(`(?i)(нагрев|подогрев|heater).*(кислород|лямбд|oxygen|o2)|(кислород|лямбд|oxygen|o2).*(нагрев|подогрев|heater)`), "o2heater"},
	{regexp.MustCompile(`(?i)кислород|лямбд|oxygen|\bo2\b`), "o2"},
	{regexp.MustCompile(`(?i)корректор\p{L}* со|со-потенциометр|co potentiometer|co trim`), "copot"},
	{regexp.MustCompile(`(?i)пропуск\p{L}* воспламен|misfire`), "misfire"},
	{regexp.MustCompile(`(?i)неровн\p{L}* дорог|rough road`), "roughroad"},
	{regexp.MustCompile(`(?i)детонац|knock`), "knock"},
	// Diesel exhaust treatment. A NOx trap is a catalyst; NOx sensors
	// come before the AdBlue system they also belong to.
	{regexp.MustCompile(`(?i)nox (adsorber|trap|storage)|накопительн\p{L}* нейтрализатор`), "catalyst"},
	{regexp.MustCompile(`(?i)\bnox\b|оксид\p{L}* азота|nitrogen oxide`), "nox"},
	{regexp.MustCompile(`(?i)мочевин|adblue|\bdef\b|reductant|восстановител|реагент|\bscr\b|urea|diesel exhaust fluid`), "scr"},
	{regexp.MustCompile(`(?i)сажев|particulate|\bdpf\b|\bfap\b|\bgpf\b|регенерац|regenerat|soot|саж[аиеу]|exhaust gas temp|exhaust temp|температур\p{L}* (отработавших|выхлопных) газов|exhaust (back )?pressure|давлени\p{L}* (отработавших|выхлопных) газов|противодавлени|fuel additive|присадк|\begt\b|hydrocarbon dos|дозатор\p{L}* топлива|топливо системы нейтрализации|aftertreatment (fuel|air|supply air|purge|atomization|ignition|failed)`), "dpf"},
	{regexp.MustCompile(`(?i)свеч\p{L}* накал|glow ?plug|накаливани|предпусков|intake air heater|grid heater|подогрев\p{L}* (впускного )?воздуха|подогревател\p{L}* (впускного )?воздуха`), "glowplug"},
	{regexp.MustCompile(`(?i)отключени\p{L}* цилиндр|cylinder deactivation|deactivation|active fuel management`), "cyldeact"},
	// Idle speed codes mention the crankshaft, so they come before it.
	{regexp.MustCompile(`(?i)холост\p{L}* ход|рдв|регулятор\p{L}* хх|idle (air|speed)`), "iac"},
	{regexp.MustCompile(`(?i)превы\p{L}* максимальн|превысил\p{L}* максимум|overspeed|speed exceeded|exceeded the maximum|ретардер|retarder|горн\p{L}* тормоз`), "generic"},
	// Valve timing: phasers, valve lift, and crankshaft/camshaft
	// correlation (both shafts named) before the two sensors.
	{regexp.MustCompile(`(?i)фазовращат|\bvvt\b|vanos|изменени\p{L}* фаз|фазы слишком|camshaft position actuator|timing over|valve timing|valve lift|rocker arm|коромысл|oil control valve|(crankshaft|коленвал|коленчат)\p{L}*.{0,40}(camshaft|распредвал|распределит)`), "vvt"},
	{regexp.MustCompile(`(?i)коленчат|дпкв|crankshaft|engine speed|частот\p{L}* вращения двигател`), "ckp"},
	{regexp.MustCompile(`(?i)распределительн\p{L}* вал|распредвал|датчик\p{L}* фаз|camshaft|датчик\p{L}* холла|hall sen`), "cmp"},
	{regexp.MustCompile(`(?i)давлени\p{L}* (моторного )?масла|oil pressure`), "oilpressure"},
	{regexp.MustCompile(`(?i)уровн\p{L}* (моторного )?масла|oil level|oil quality|качеств\p{L}* (моторного )?масла|состояни\p{L}* (моторного )?масла|oil (deteriorat|condition|life)|температур\p{L}* (моторного )?масла|oil temp`), "oillevel"},
	{regexp.MustCompile(`(?i)уровн\p{L}* (охлаждающей жидкости|ож)|coolant level|насос\p{L}* (системы )?охлажд|насос\p{L}* охлаждающей|coolant pump|water pump|помп[аеуы]|coolant (pressure|valve|bypass)|давлени\p{L}* охлажд|(нагрев|подогрев)\p{L}* термостат|thermostat heater`), "coolant"},
	{regexp.MustCompile(`(?i)термостат|thermostat|переохлажд|overcool`), "thermostat"},
	{regexp.MustCompile(`(?i)турбо|turbo|supercharg|наддув|\bboost\b|overboost|underboost|wastegate|вестгейт|\bvgt\b|изменяемой геометри|интеркулер|intercooler|charge air`), "turbo"},
	{regexp.MustCompile(`(?i)вторичн\p{L}* воздух|secondary air|air switching valve|air injection`), "secair"},
	{regexp.MustCompile(`(?i)расход\p{L}* воздуха|дмрв|mass air|air flow`), "maf"},
	{regexp.MustCompile(`(?i)абсолютного давления|manifold (absolute )?pressure|атмосферн\p{L}* давлени|barometric|atmospheric pressure|давлени\p{L}* воздуха во впуск|давлени\p{L}* во впускном коллектор|(inlet|intake) air pressure|intake manifold (\d )?(absolute )?pressure`), "map"},
	{regexp.MustCompile(`(?i)температур\p{L}* (охлажд|ож)|coolant temp`), "ect"},
	{regexp.MustCompile(`(?i)температур\p{L}* (воздуха|на впуске|во впускном)|intake air temp|air temperature|intake manifold temp`), "iat"},
	{regexp.MustCompile(`(?i)заслонк\p{L}* (впускного коллектора|впуска|выпуска)|вихрев\p{L}* заслонк|геометри\p{L}* впускного|swirl|tumble|manifold (runner|tuning)|runner control|\bimt\b|exhaust (butterfly|flap)|butterfly valve|air cleaner inlet`), "flaps"},
	{regexp.MustCompile(`(?i)рециркуляц|\begr\b`), "egr"},
	{regexp.MustCompile(`(?i)усилител\p{L}* тормоз|brake booster|вакуумн\p{L}* насос|vacuum pump|vacuum reservoir|вакуумн\p{L}* ресивер`), "vacuum"},
	// The brake pedal is read by the brake switch, not the throttle.
	{regexp.MustCompile(`(?i)brake (pedal )?(switch|position)|brake pedal|выключател\p{L}* (стоп|тормоз|педали тормоза)|педал\p{L}* тормоза|stop ?lamp|стоп-сигнал|brake (light|lamp)`), "brakeswitch"},
	{regexp.MustCompile(`(?i)электронн\p{L}* (дроссел|педал)|throttle (valve )?actuator|привод\p{L}* (дроссел|заслонк)|педал\p{L}* (газа|акселератор)|accelerator pedal|pedal position|drive.by.wire|базов\p{L}* настройк|basic setting|адаптаци\p{L}* (дроссел|заслонк)|throttle (body )?adaptation`), "ethrottle"},
	{regexp.MustCompile(`(?i)дроссел|throttle position`), "tps"},
	// Fuel system: the tank pressure belongs to the evaporative system.
	{regexp.MustCompile(`(?i)давлени\p{L}* в (топливном )?баке|tank pressure|паров топлива|fuel vapou?r`), "evap"},
	{regexp.MustCompile(`(?i)вод\p{L}* в (дизельном )?топлив|water in fuel|подогрев\p{L}* (топлив|фильтр)|fuel (supply |filter )?heater|топливн\p{L}* фильтр|fuel filter|water separator`), "waterinfuel"},
	{regexp.MustCompile(`(?i)температур\p{L}* топлива|fuel temp|fuel composition|состав\p{L}* топлива|ethanol|этанол|flex.?fuel`), "fueltemp"},
	{regexp.MustCompile(`(?i)давлени\p{L}*( в)? топлив|топливн\p{L}* рамп|рамп[аеуы]|fuel (rail |system )?pressure|rail( \d)? pressure|injection pump|насос\p{L}* высокого давления|тнвд|high.pressure (fuel )?pump|fuel volume regulator|регулятор\p{L}* (объёма|давления) топлива|fuel metering|fuel (system )?leak|утечк\p{L}*( в)? топлив|low pressure fuel|fuel shutoff|отсечк\p{L}* топлива|fuel delivery|injector control pressure|давлени\p{L}* впрыск|injection (control )?pressure`), "fuelpressure"},
	{regexp.MustCompile(`(?i)форсунк|injector|цикловой подач|момент\p{L}* впрыска|injection (quantity|timing)`), "injector"},
	{regexp.MustCompile(`(?i)бензонасос|топливн\p{L}* насос|подкачивающ|fuel pump|fuel supply pump|lift pump`), "fuelpump"},
	{regexp.MustCompile(`(?i)уровн\p{L}* топлива|fuel level|fuel gauge|fuel sender|указател\p{L}* уровня топлива`), "fuellevel"},
	// The ignition switch is not part of the ignition coils.
	{regexp.MustCompile(`(?i)замк\p{L}* зажигания|замок зажигания|выключател\p{L}* зажигания|ignition switch`), "switch"},
	{regexp.MustCompile(`(?i)катушк|зажигани|формировател\p{L}* высокого напряжения|ignition`), "coil"},
	// After the coils: "high voltage generator" is the ignition.
	{regexp.MustCompile(`(?i)генератор|alternator|generator|charging|зарядк|систем\p{L}* заряд`), "charging"},
	{regexp.MustCompile(`(?i)evaporator|испарител|refrigerant|хладагент|компрессор\p{L}* кондиц|a/c compressor`), "aircon"},
	{regexp.MustCompile(`(?i)адсорбер|продувки|canister|purge|evap`), "evap"},
	{regexp.MustCompile(`(?i)нейтрализатор|катализатор|catalyst`), "catalyst"},
	{regexp.MustCompile(`(?i)вентилятор|\bfan\b`), "fan"},
	{regexp.MustCompile(`(?i)круиз|cruise|speed control|регулятор\p{L}* скорости|distance (range )?sensor`), "cruise"},
	{regexp.MustCompile(`(?i)давлени\p{L}* (воздуха )?в шин|\btires?\b|\btyres?\b|\btpms\b`), "tpms"},
	{regexp.MustCompile(`(?i)(^|[^\p{L}])абс([^\p{L}]|$)|\babs\b|антиблок|\besp\b|\besc\b|курсов\p{L}* устойчив|стабилизац|stability|traction control|противобукс|wheel speed|скорост\p{L}* (вращения )?колес|датчик\p{L}* колес|tone (ring|wheel)|задающ\p{L}* кольц|\byaw\b|рыскани|(lateral|longitudinal) acc|(поперечн|продольн)\p{L}* ускорен|brake pressure|давлени\p{L}* в тормоз|brake fluid|тормозн\p{L}* жидкост|steering (wheel )?(angle|position)|угл\p{L}* поворота руля|положени\p{L}* руля|\bebs\b|\basr\b|pressure modulator|модулятор\p{L}* давлени|relay valve|релейн\p{L}* клапан`), "abs"},
	{regexp.MustCompile(`(?i)рулев|гидроусилител|усилител\p{L}* руля|электроусилител|power steering|steering|\beps\b`), "steering"},
	{regexp.MustCompile(`(?i)скорост\p{L}* (автомобиля|движения)|vehicle speed|датчик\p{L}* скорости|сигнал\p{L}* скорости|speed sensor|speed signal`), "vss"},
	{regexp.MustCompile(`(?i)бедн|too lean|\blean\b`), "lean"},
	{regexp.MustCompile(`(?i)богат|too rich|\brich\b`), "rich"},
	{regexp.MustCompile(`(?i)fuel trim|коррекци\p{L}* топливоподач|адаптаци\p{L}* смеси|mixture adaptation|mixture correction|коррекци\p{L}* смеси`), "fueltrim"},
	{regexp.MustCompile(`(?i)опорн\p{L}* напряжени|reference voltage|sensor supply|питани\p{L}* датчиков|питани\p{L}* 5 ?в([^\p{L}]|$)|\b5 ?v dc supply`), "ref5v"},
	{regexp.MustCompile(`(?i)кузов|body control|двер|door|стеклоподъ|window|wiper|стеклоочист|омывател|washer|headl|фар[аыеуо]|tail ?(lamp|light)|fog ?(lamp|light)|turn signal|указател\p{L}* поворот|зеркал|mirror|central lock|центральн\p{L}* замк|sunroof|люк|\bhorn\b|звуков\p{L}* сигнал|сидень|\bseats?\b|отопител|печк|\bhvac\b|blend door|климат|climate|running light|ходов\p{L}* огн`), "body"},
	{regexp.MustCompile(`(?i)лампы|лампа|lamp|\bmil\b`), "mil"},
	// "Short to battery voltage in the relay circuit" is about the
	// circuit, not the supply, so outputs come before the voltage.
	{regexp.MustCompile(`(?i)цепи (главного )?реле|реле кондиционера|эпхх|тахометр|расходомер|relay|tachometer`), "outputcircuit"},
	{regexp.MustCompile(`(?i)кондиционер|\ba/c\b|air condition`), "aircon"},
	{regexp.MustCompile(`(?i)выключател|переключател|концевик|кнопк|\bswitch|\bbutton`), "switch"},
	{regexp.MustCompile(`(?i)напряжени|бортов\p{L}* сет|voltage|battery`), "voltage"},
	{regexp.MustCompile(`(?i)\bcan\b|связ|communication|lost|шин\p{L}* данных|data bus|network|\bj1939\b`), "network"},
	{regexp.MustCompile(`(?i)шасси|chassis|подвеск|suspension|амортиз|ride height|пневмоподвес|стояночн\p{L}* тормоз|parking brake`), "chassis"},
	{regexp.MustCompile(`(?i)озу|пзу|\bram\b|\brom\b|eeprom|контрольн\p{L}* сумм|checksum|блок\p{L}* управления|контроллер|control (unit|module)|процессор|processor|памят|memory|calibration (memory|module)|модул\p{L}* калибровк`), "ecu"},
}

// Match returns the id of the advice for a code ("generic" when nothing
// specific is known). desc is the code's description, used for
// manufacturer codes.
func Match(code string, desc i18n.Text) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) == 5 && code[0] == 'U' {
		return "network"
	}
	// An SAE code: P, C or B, a digit 0-3 and three hex digits.
	sae := false
	if len(code) == 5 && strings.IndexByte("PCB", code[0]) >= 0 && code[1] >= '0' && code[1] <= '3' {
		if n, err := strconv.ParseUint(code[1:], 16, 16); err == nil {
			sae = true
			for _, r := range saeRanges {
				if code[0] == r.letter && int(n) >= r.lo && int(n) <= r.hi {
					return r.id
				}
			}
		}
	}
	text := desc.Get("ru") + " " + desc.Get("en")
	for _, k := range keywords {
		if k.re.MatchString(text) {
			return k.id
		}
	}
	// A body or chassis code still gets the advice of its area.
	if sae {
		switch code[0] {
		case 'B':
			return "body"
		case 'C':
			return "chassis"
		}
	}
	return "generic"
}
