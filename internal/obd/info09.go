package obd

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// Service 09 beyond the VIN: which info types a unit has, calibration
// verification numbers and the in-use monitor performance ratios.

// InfoSupported returns the mode 09 info types each control unit
// supports, from info type 00. K-Line answers carry a message count
// before the mask, CAN answers do not.
func (c *Client) InfoSupported(ctx context.Context) (map[uint32]map[byte]bool, error) {
	req := []byte{0x09, 0x00}
	if c.UDS {
		req = didRequest(didInfo, 0x00)
	}
	msgs, err := c.Query(ctx, req)
	if err != nil {
		return nil, err
	}
	out := map[uint32]map[byte]bool{}
	for _, m := range msgs {
		var mask []byte
		switch {
		case c.UDS:
			if len(m.Data) < 7 || m.Data[0] != 0x62 || m.Data[1] != didInfo || m.Data[2] != 0x00 {
				continue
			}
			mask = m.Data[3:]
		case len(m.Data) < 6 || m.Data[0] != 0x49 || m.Data[1] != 0x00:
			continue
		default:
			mask = m.Data[2:]
			if !c.CAN && len(mask) >= 5 {
				mask = mask[1:]
			}
		}
		set := map[byte]bool{}
		for i := 0; i < 32; i++ {
			if mask[i/8]&(0x80>>(i%8)) != 0 {
				set[byte(i+1)] = true
			}
		}
		out[m.Src] = set
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("obd: no control unit reported its info types")
	}
	return out, nil
}

// CVNs reads the calibration verification numbers (info type 06): one
// four-byte checksum per calibration, in the order of the calibration
// IDs (info type 04).
func (c *Client) CVNs(ctx context.Context) (map[uint32][]string, error) {
	recs, err := c.InfoRecords(ctx, 0x06)
	if err != nil {
		return nil, err
	}
	out := map[uint32][]string{}
	for src, data := range recs {
		if c.UDS {
			data = stripCount(data, 4)
		}
		for i := 0; i+4 <= len(data); i += 4 {
			out[src] = append(out[src], fmt.Sprintf("%08X", binary.BigEndian.Uint32(data[i:])))
		}
	}
	return out, nil
}

// Ratio is one in-use monitor performance ratio: how often a monitor
// completed against how often its conditions were met.
type Ratio struct {
	ID         string    `json:"id"`
	Name       i18n.Text `json:"name"`
	Completed  int       `json:"completed"`  // numerator
	Conditions int       `json:"conditions"` // denominator
}

// Value is completed / conditions (0 when the conditions never came).
func (r Ratio) Value() float64 {
	if r.Conditions == 0 {
		return 0
	}
	return float64(r.Completed) / float64(r.Conditions)
}

// Performance is the in-use performance tracking of one control unit
// (info type 08 for spark ignition, 0B for compression ignition).
type Performance struct {
	Diesel     bool    `json:"diesel"`
	Conditions int     `json:"conditions"` // general denominator: OBD monitoring conditions met
	Ignitions  int     `json:"ignitions"`  // ignition cycle counter
	Ratios     []Ratio `json:"ratios"`
}

func ratio(id, en, ru string) Ratio { return Ratio{ID: id, Name: i18n.T(en, ru)} }

// The monitors of info type 08 (SAE J1979), after the two counters.
var sparkRatios = []Ratio{
	ratio("cat1", "Catalyst, bank 1", "Нейтрализатор, банк 1"),
	ratio("cat2", "Catalyst, bank 2", "Нейтрализатор, банк 2"),
	ratio("o2s1", "Oxygen sensor, bank 1", "Датчик кислорода, банк 1"),
	ratio("o2s2", "Oxygen sensor, bank 2", "Датчик кислорода, банк 2"),
	ratio("egr", "EGR and/or VVT", "Рециркуляция ОГ и/или фазы ГРМ"),
	ratio("air", "Secondary air", "Вторичный воздух"),
	ratio("evap", "Evaporative system", "Система улавливания паров топлива"),
	ratio("so2s1", "Secondary oxygen sensor, bank 1", "Второй датчик кислорода, банк 1"),
	ratio("so2s2", "Secondary oxygen sensor, bank 2", "Второй датчик кислорода, банк 2"),
}

// The monitors of info type 0B (compression ignition).
var dieselRatios = []Ratio{
	ratio("hccat", "NMHC catalyst", "Катализатор NMHC"),
	ratio("ncat", "NOx catalyst (SCR)", "Катализатор NOx (SCR)"),
	ratio("nads", "NOx adsorber", "Накопитель NOx"),
	ratio("pm", "Particulate filter", "Сажевый фильтр"),
	ratio("egs", "Exhaust gas sensor", "Датчик отработавших газов"),
	ratio("egr", "EGR and/or VVT", "Рециркуляция ОГ и/или фазы ГРМ"),
	ratio("bp", "Boost pressure", "Давление наддува"),
	ratio("fuel", "Fuel system", "Топливная система"),
}

// ParsePerformance decodes the data of info type 08 or 0B (after the
// 49 xx [count] header): two-byte counters, the general denominator and
// the ignition counter first, then a completed/conditions pair for each
// monitor.
func ParsePerformance(info byte, data []byte) (Performance, bool) {
	if len(data) < 4 {
		return Performance{}, false
	}
	u := func(i int) int { return int(binary.BigEndian.Uint16(data[2*i:])) }
	p := Performance{Diesel: info == 0x0B, Conditions: u(0), Ignitions: u(1)}
	names := sparkRatios
	if p.Diesel {
		names = dieselRatios
	}
	for i, r := range names {
		n := 2 + 2*i
		if 2*(n+2) > len(data) {
			break
		}
		r.Completed, r.Conditions = u(n), u(n+1)
		p.Ratios = append(p.Ratios, r)
	}
	return p, true
}

// Performance reads the in-use performance tracking of every unit that
// reports it.
func (c *Client) Performance(ctx context.Context, info byte) (map[uint32]Performance, error) {
	recs, err := c.InfoRecords(ctx, info)
	if err != nil {
		return nil, err
	}
	out := map[uint32]Performance{}
	for src, data := range recs {
		if c.UDS && len(data)%2 == 1 {
			data = data[1:] // the count of values
		}
		if p, ok := ParsePerformance(info, data); ok {
			out[src] = p
		}
	}
	return out, nil
}
