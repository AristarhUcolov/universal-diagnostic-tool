package sim

import (
	"fmt"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// Variant describes a simulated vehicle.
type Variant struct {
	ID   string    `json:"id"`
	Name i18n.Text `json:"name"`
	Bus  string    `json:"bus"` // kline, can, doip, j1708
}

// Variants lists the simulated vehicles.
var Variants = []Variant{
	{"gaz-mikas", i18n.T("GAZ-3110 Volga, ZMZ-406, Микас-7.1 (legacy K-Line)", "ГАЗ-3110 «Волга», ЗМЗ-406, Микас-7.1 (ранний K-Line)"), "kline"},
	{"vaz-j72", i18n.T("VAZ-2112, Январь-7.2 (KWP2000 + OBD)", "ВАЗ-2112, Январь-7.2 (KWP2000 + OBD)"), "kline"},
	{"vaz-m154", i18n.T("VAZ-2110, Bosch M1.5.4N Euro-2 (KWP2000)", "ВАЗ-2110, Bosch M1.5.4N Euro-2 (KWP2000)"), "kline"},
	{"vaz-r83", i18n.T("VAZ-21093, Январь-5 Russia-83 (KWP2000, no O2 sensor)", "ВАЗ-21093, Январь-5 Россия-83 (KWP2000, без ДК)"), "kline"},
	{"obd-kline", i18n.T("European car 2002, OBD-II on ISO 9141-2", "Европейский автомобиль 2002, OBD-II по ISO 9141-2"), "kline"},
	{"vag-kline", i18n.T("VW Golf IV 1.8T, KW1281", "VW Golf IV 1.8T, KW1281"), "kline"},
	{"can", i18n.T("Modern car, OBD-II + UDS on CAN 500k", "Современный автомобиль, OBD-II + UDS по CAN 500k"), "can"},
	{"can-fd", i18n.T("Car from 2021, UDS on CAN FD 500k / 2M", "Автомобиль 2021 года, UDS по CAN FD 500k / 2M"), "can"},
	{"can-onuds", i18n.T("Car of model year 2027, OBD on UDS (SAE J1979-2)", "Автомобиль 2027 модельного года, OBD по UDS (SAE J1979-2)"), "can"},
	{"vag-can", i18n.T("VW Passat B6, TP 2.0 on CAN", "VW Passat B6, TP 2.0 по CAN"), "can"},
	{"truck", i18n.T("Truck, SAE J1939 on CAN 250k", "Грузовик, SAE J1939 по CAN 250k"), "can"},
	{"truck-j1708", i18n.T("Truck about 2000, SAE J1708/J1587 (engine, transmission, ABS)", "Грузовик около 2000 г., SAE J1708/J1587 (двигатель, АКПП, ABS)"), "j1708"},
	{"moto-suzuki", i18n.T("Motorcycle, Suzuki SDS on K-Line (KWP2000, address 12)", "Мотоцикл, Suzuki SDS по K-Line (KWP2000, адрес 12)"), "kline"},
	{"moto-kawasaki", i18n.T("Motorcycle, Kawasaki KDS on K-Line (KWP2000, address 11)", "Мотоцикл, Kawasaki KDS по K-Line (KWP2000, адрес 11)"), "kline"},
	{"moto-honda", i18n.T("Motorcycle, Honda CBR600RR, PGM-FI on K-Line (Honda protocol)", "Мотоцикл, Honda CBR600RR, PGM-FI по K-Line (протокол Honda)"), "kline"},
	{"doip", i18n.T("Car with Ethernet diagnostics (DoIP)", "Автомобиль с диагностикой по Ethernet (DoIP)"), "doip"},
}

// World is a running simulated vehicle.
type World struct {
	Variant string
	Engine  *Engine
	KLine   *KBus
	CAN     *CANBus
	Truck   *TruckEngine
	J1708   *J1708Bus
	DoIP    *DoIPServer
	// Units are the extra UDS control units on the CAN bus, by name.
	Units map[string]*UDSUnit
}

// NewWorld builds a simulated vehicle.
func NewWorld(variant string) (*World, error) {
	e := NewEngine()
	w := &World{Variant: variant, Engine: e}
	switch variant {
	case "gaz-mikas":
		w.KLine = NewKBus()
		w.KLine.Attach(NewLegacyNode(e))
	case "vaz-j72", "vaz-m154", "vaz-r83":
		v := map[string]VAZVariant{"vaz-j72": VariantJ72, "vaz-m154": VariantEuro2, "vaz-r83": VariantR83}[variant]
		app := NewVAZApp(e, v)
		node := NewKWPNode(0x10, app)
		if v == VariantJ72 {
			app.OBD = NewOBDApp(e, "ECM-Jan72")
			node.Functional = true
			node.LenByteFrom = 20
		}
		w.KLine = NewKBus()
		w.KLine.Attach(node)
	case "obd-kline":
		w.KLine = NewKBus()
		w.KLine.Attach(NewISO9141Node(0x10, NewOBDApp(e, "ECM")))
	case "moto-suzuki", "moto-kawasaki":
		var node *KWPNode
		if variant == "moto-suzuki" {
			node = NewKWPNode(0x12, NewSuzukiApp(e))
		} else {
			node = NewKWPNode(0x11, NewKawasakiApp(e))
		}
		// Key bytes EA 8F: the length always goes into a separate byte.
		node.KB1, node.LenByteFrom, node.StrictLenByte = 0xEA, 1, true
		w.KLine = NewKBus()
		w.KLine.Attach(node)
	case "moto-honda":
		w.KLine = NewKBus()
		w.KLine.Attach(NewHondaNode(e))
	case "vag-kline":
		w.KLine = NewKBus()
		w.KLine.Attach(NewKW1281Node(e))
	case "can":
		w.CAN = NewCANBus(500000)
		eng := NewOBDApp(e, "ECM-EngineControl")
		eng.UDS = true
		tcm := NewOBDApp(e, "TCM-TransmissionCtl")
		tcm.Minor = true
		w.CAN.AttachISOTP("ecm", 0x7E8, 0x7E0, 0x7DF, false, eng)
		w.CAN.AttachISOTP("tcm", 0x7E9, 0x7E1, 0x7DF, false, tcm)
		// Chassis and body units that only the system scan finds; they
		// answer at request + 8, as on Toyota, Hyundai or Ford.
		w.Units = map[string]*UDSUnit{
			"abs":    NewUDSUnit("ABS-ESP SIM8", "SIM-44510-A", "SimBrake").Store("C0031", 0x01, 0x2F),
			"airbag": NewUDSUnit("SRS-AIRBAG SIM2", "SIM-89170-B", "SimSafety"),
		}
		w.CAN.AttachISOTP("abs", 0x7B8, 0x7B0, 0, false, w.Units["abs"])
		w.CAN.AttachISOTP("airbag", 0x788, 0x780, 0, false, w.Units["airbag"])
	case "can-onuds":
		w.CAN = NewCANBus(500000)
		eng := NewOBDApp(e, "ECM-EngineControl")
		eng.UDS, eng.OnUDS = true, true
		tcm := NewOBDApp(e, "TCM-TransmissionCtl")
		tcm.Minor, tcm.OnUDS = true, true
		w.CAN.AttachISOTP("ecm", 0x7E8, 0x7E0, 0x7DF, false, eng)
		w.CAN.AttachISOTP("tcm", 0x7E9, 0x7E1, 0x7DF, false, tcm)
	case "can-fd":
		w.CAN = NewCANBus(500000)
		w.CAN.FD = true
		eng := NewOBDApp(e, "ECM-EngineControl-FD")
		eng.UDS = true
		w.CAN.AttachISOTP("ecm", 0x7E8, 0x7E0, 0x7DF, false, eng)
	case "vag-can":
		w.CAN = NewCANBus(500000)
		w.CAN.AttachTP20(0x01, &VAGApp{Engine: e})
		eng := NewOBDApp(e, "ECM")
		w.CAN.AttachISOTP("ecm", 0x7E8, 0x7E0, 0x7DF, false, eng)
	case "truck":
		w.CAN = NewCANBus(250000)
		w.Truck = w.CAN.AttachJ1939Engine(e)
	case "truck-j1708":
		w.J1708 = NewJ1708Bus(e)
	case "doip":
		app := NewOBDApp(e, "ECM")
		app.UDS = true
		srv, err := StartDoIP("127.0.0.1:0", app)
		if err != nil {
			return nil, err
		}
		w.DoIP = srv
	default:
		return nil, fmt.Errorf("unknown simulated vehicle %q", variant)
	}
	return w, nil
}

// Close stops the simulation.
func (w *World) Close() {
	if w.KLine != nil {
		w.KLine.Close()
	}
	if w.CAN != nil {
		w.CAN.Close()
	}
	if w.DoIP != nil {
		w.DoIP.Close()
	}
	if w.J1708 != nil {
		w.J1708.Close()
	}
}
