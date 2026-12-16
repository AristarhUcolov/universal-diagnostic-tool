// Package vin decodes vehicle identification numbers (ISO 3779, ISO
// 3780, and the North American rules of 49 CFR 565): the manufacturer
// and country from the first three characters (WMI), the model year from
// the tenth, and the check digit in the ninth. Everything works offline
// from embedded tables.
//
// What a VIN tells depends on where the vehicle was made for: in North
// America and China the check digit and the model year character are
// mandatory, elsewhere many manufacturers use them too but nothing
// requires it. The decoder says how sure each answer is instead of
// guessing.
package vin

import (
	"fmt"
	"strings"
	"time"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// Check digit states.
const (
	CheckValid   = "valid"   // the ninth character matches the computed digit
	CheckInvalid = "invalid" // it does not: a typo, or a market that does not use it
	CheckNotUsed = "unused"  // the market does not require one and the character is not a digit or X
)

// Info is a decoded VIN.
type Info struct {
	VIN   string `json:"vin"`
	Valid bool   `json:"valid"` // 17 characters from the allowed alphabet
	// Problems lists what is wrong with the number (empty when valid).
	Problems []i18n.Text `json:"problems,omitempty"`

	WMI string `json:"wmi"` // world manufacturer identifier (1–3)
	VDS string `json:"vds"` // vehicle descriptor section (4–9)
	VIS string `json:"vis"` // vehicle identifier section (10–17)

	Region       i18n.Text `json:"region,omitempty"`
	Country      i18n.Text `json:"country,omitempty"`
	Manufacturer string    `json:"manufacturer,omitempty"`
	// SmallMaker: the third character is 9, the manufacturer builds fewer
	// than 1000 vehicles a year and is identified by characters 12–14.
	SmallMaker bool   `json:"smallMaker,omitempty"`
	MakerCode  string `json:"makerCode,omitempty"`
	Kind       string `json:"kind,omitempty"` // car, light-truck, truck, moto, bus, trailer, agri (when the WMI tells)

	Check         string `json:"check"`                   // valid, invalid, unused
	CheckExpected string `json:"checkExpected,omitempty"` // the computed check character
	CheckRequired bool   `json:"checkRequired"`           // North America and China

	// ModelYear is the most likely model year (0 when position 10 is not
	// a year character); Years lists every year the character can mean.
	ModelYear int   `json:"modelYear,omitempty"`
	Years     []int `json:"years,omitempty"`
	// YearSure: the market requires the year character (North America,
	// China) and the 30-year cycle could be resolved.
	YearSure bool   `json:"yearSure"`
	Plant    string `json:"plant,omitempty"`  // position 11
	Serial   string `json:"serial,omitempty"` // positions 12–17
}

// alphabet: digits and capital letters except I, O and Q.
func allowed(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z' && c != 'I' && c != 'O' && c != 'Q')
}

// Normalize upper-cases a VIN and removes spaces and dashes.
func Normalize(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\t' {
			return -1
		}
		return r
	}, s)
}

// transliteration of letters for the check digit (49 CFR 565.15).
var translit = map[byte]int{
	'A': 1, 'B': 2, 'C': 3, 'D': 4, 'E': 5, 'F': 6, 'G': 7, 'H': 8,
	'J': 1, 'K': 2, 'L': 3, 'M': 4, 'N': 5, 'P': 7, 'R': 9,
	'S': 2, 'T': 3, 'U': 4, 'V': 5, 'W': 6, 'X': 7, 'Y': 8, 'Z': 9,
}

var weights = [17]int{8, 7, 6, 5, 4, 3, 2, 10, 0, 9, 8, 7, 6, 5, 4, 3, 2}

// CheckDigit computes the ninth character of a 17-character VIN ('0'–'9'
// or 'X'). ok is false when the VIN has the wrong length or characters.
func CheckDigit(v string) (byte, bool) {
	if len(v) != 17 {
		return 0, false
	}
	sum := 0
	for i := 0; i < 17; i++ {
		c := v[i]
		var n int
		switch {
		case c >= '0' && c <= '9':
			n = int(c - '0')
		default:
			t, ok := translit[c]
			if !ok {
				return 0, false
			}
			n = t
		}
		sum += n * weights[i]
	}
	r := sum % 11
	if r == 10 {
		return 'X', true
	}
	return byte('0' + r), true
}

// yearChars is the model year cycle starting with 1980 (A) and 2010 (A):
// letters without I, O, Q, U, Z, then the digits 1–9.
const yearChars = "ABCDEFGHJKLMNPRSTVWXY123456789"

// Years returns the model years position 10 can stand for (one per
// 30-year cycle from 1980 up to the next year), newest first.
func Years(c byte, now time.Time) []int {
	i := strings.IndexByte(yearChars, c)
	if i < 0 {
		return nil
	}
	var out []int
	limit := now.Year() + 1
	for y := 1980 + i; y <= limit; y += 30 {
		out = append([]int{y}, out...)
	}
	return out
}

// Decode decodes a VIN. It never fails: problems are listed in the
// result, and whatever can be read from a damaged or short number is
// still filled in.
func Decode(s string) Info {
	return decodeAt(s, time.Now())
}

func decodeAt(s string, now time.Time) Info {
	v := Normalize(s)
	in := Info{VIN: v}
	bad := false
	for i := 0; i < len(v); i++ {
		if !allowed(v[i]) {
			bad = true
			c := string(v[i])
			switch v[i] {
			case 'I', 'O', 'Q':
				in.Problems = append(in.Problems, i18n.T(
					fmt.Sprintf("position %d: %q is never used in a VIN (it is probably %s)", i+1, c, map[byte]string{'I': "1", 'O': "0", 'Q': "0"}[v[i]]),
					fmt.Sprintf("позиция %d: буква %q в VIN не используется (вероятно, это %s)", i+1, c, map[byte]string{'I': "1", 'O': "0", 'Q': "0"}[v[i]])))
			default:
				in.Problems = append(in.Problems, i18n.T(
					fmt.Sprintf("position %d: %q is not allowed in a VIN", i+1, c),
					fmt.Sprintf("позиция %d: символ %q в VIN недопустим", i+1, c)))
			}
		}
	}
	if len(v) != 17 {
		in.Problems = append(in.Problems, i18n.T(
			fmt.Sprintf("a VIN has 17 characters, this one has %d", len(v)),
			fmt.Sprintf("в VIN 17 символов, здесь %d", len(v))))
	}
	in.Valid = !bad && len(v) == 17
	if len(v) >= 3 {
		in.WMI = v[:3]
		in.Region, in.Country = Country(v[:2])
		if w, ok := lookupWMI(v[:3]); ok {
			in.Manufacturer, in.Kind = w.name, w.kind
		}
		in.SmallMaker = v[2] == '9'
	}
	if len(v) >= 9 {
		in.VDS = v[3:9]
	}
	if len(v) >= 10 {
		in.VIS = v[9:]
	}
	if len(v) >= 11 {
		in.Plant = v[10:11]
	}
	if len(v) >= 12 {
		in.Serial = v[11:]
	}
	if in.SmallMaker && len(v) >= 14 {
		in.MakerCode = v[:3] + v[11:14]
		if w, ok := lookupWMI(in.MakerCode); ok {
			in.Manufacturer, in.Kind = w.name, w.kind
		}
	}
	na := len(v) > 0 && v[0] >= '1' && v[0] <= '5'
	cn := len(v) > 0 && v[0] == 'L'
	in.CheckRequired = na || cn
	in.Check = CheckNotUsed
	if in.Valid {
		exp, _ := CheckDigit(v)
		in.CheckExpected = string(exp)
		switch {
		case v[8] == exp:
			in.Check = CheckValid
		case in.CheckRequired || (v[8] >= '0' && v[8] <= '9') || v[8] == 'X':
			in.Check = CheckInvalid
		}
		if in.Check == CheckInvalid && in.CheckRequired {
			in.Problems = append(in.Problems, i18n.T(
				fmt.Sprintf("the check digit (position 9) is %c, the number gives %c: a character is probably mistyped", v[8], exp),
				fmt.Sprintf("контрольная цифра (позиция 9) — %c, а по номеру выходит %c: вероятно, где-то опечатка", v[8], exp)))
		}
	}
	if len(v) >= 10 {
		in.Years = Years(v[9], now)
		if len(in.Years) > 0 {
			in.ModelYear = in.Years[0]
			// 49 CFR 565.15: for cars, multipurpose vehicles and light
			// trucks a digit in position 7 means 1980–2009, a letter
			// 2010–2039. Heavy trucks, buses, trailers and motorcycles
			// are not bound by it.
			light := in.Kind == "" || in.Kind == "car" || in.Kind == "light-truck"
			if na && light && len(v) >= 7 && len(in.Years) > 1 {
				old := v[6] >= '0' && v[6] <= '9'
				for _, y := range in.Years {
					if (old && y < 2010) || (!old && y >= 2010 && y < 2040) {
						in.ModelYear = y
						break
					}
				}
			}
			in.YearSure = (na || cn) && (len(in.Years) == 1 || (na && light))
		}
	}
	return in
}
