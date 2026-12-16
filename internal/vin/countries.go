package vin

import (
	"strings"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// order is the sequence used by the ISO 3780 country allocations:
// "XS–XW" means XS, XT, XU, XV, XW, and the digits follow Z with 0 last.
const order = "ABCDEFGHJKLMNPRSTUVWXYZ1234567890"

// region by the first character (ISO 3780).
func regionOf(c byte) i18n.Text {
	switch {
	case c >= 'A' && c <= 'H':
		return i18n.T("Africa", "Африка")
	case c >= 'J' && c <= 'R':
		return i18n.T("Asia", "Азия")
	case c >= 'S' && c <= 'Z':
		return i18n.T("Europe", "Европа")
	case c >= '1' && c <= '5':
		return i18n.T("North America", "Северная Америка")
	case c == '6' || c == '7':
		return i18n.T("Oceania", "Океания")
	case c == '8' || c == '9':
		return i18n.T("South America", "Южная Америка")
	}
	return nil
}

type allocation struct {
	from, to string // two-character range, inclusive, in ISO 3780 order
	name     i18n.Text
}

// allocations are the country ranges of the first two characters that
// are in common use. Ranges not listed fall back to the region.
var allocations = []allocation{
	{"AA", "AH", i18n.T("South Africa", "ЮАР")},
	{"JA", "J0", i18n.T("Japan", "Япония")},
	{"KF", "KK", i18n.T("Israel", "Израиль")},
	{"KL", "KR", i18n.T("South Korea", "Южная Корея")},
	{"LA", "L0", i18n.T("China", "Китай")},
	{"MA", "ME", i18n.T("India", "Индия")},
	{"MF", "MK", i18n.T("Indonesia", "Индонезия")},
	{"ML", "MR", i18n.T("Thailand", "Таиланд")},
	{"NA", "NE", i18n.T("Iran", "Иран")},
	{"NF", "NK", i18n.T("Pakistan", "Пакистан")},
	{"NL", "NR", i18n.T("Turkey", "Турция")},
	{"PA", "PE", i18n.T("Philippines", "Филиппины")},
	{"PF", "PK", i18n.T("Singapore", "Сингапур")},
	{"PL", "PR", i18n.T("Malaysia", "Малайзия")},
	{"RF", "RK", i18n.T("Taiwan", "Тайвань")},
	{"RL", "RM", i18n.T("Vietnam", "Вьетнам")},
	{"SA", "SM", i18n.T("United Kingdom", "Великобритания")},
	{"SN", "ST", i18n.T("Germany (former GDR allocation)", "Германия (бывшая ГДР)")},
	{"SU", "SZ", i18n.T("Poland", "Польша")},
	{"TA", "TH", i18n.T("Switzerland", "Швейцария")},
	{"TJ", "TP", i18n.T("Czech Republic", "Чехия")},
	{"TR", "TV", i18n.T("Hungary", "Венгрия")},
	{"TW", "T1", i18n.T("Portugal", "Португалия")},
	{"UH", "UM", i18n.T("Denmark", "Дания")},
	{"UN", "UT", i18n.T("Ireland", "Ирландия")},
	{"UU", "UX", i18n.T("Romania", "Румыния")},
	{"U5", "U7", i18n.T("Slovakia", "Словакия")},
	{"VA", "VE", i18n.T("Austria", "Австрия")},
	{"VF", "VR", i18n.T("France", "Франция")},
	{"VS", "VW", i18n.T("Spain", "Испания")},
	{"V3", "V5", i18n.T("Croatia", "Хорватия")},
	{"V6", "V0", i18n.T("Estonia", "Эстония")},
	{"WA", "W0", i18n.T("Germany", "Германия")},
	{"XA", "XE", i18n.T("Bulgaria", "Болгария")},
	{"XF", "XK", i18n.T("Greece", "Греция")},
	{"XL", "XR", i18n.T("Netherlands", "Нидерланды")},
	{"XS", "XW", i18n.T("Russia / former USSR", "Россия / бывший СССР")},
	{"XX", "X2", i18n.T("Luxembourg", "Люксембург")},
	{"X3", "X0", i18n.T("Russia", "Россия")},
	{"YA", "YE", i18n.T("Belgium", "Бельгия")},
	{"YF", "YK", i18n.T("Finland", "Финляндия")},
	{"YS", "YW", i18n.T("Sweden", "Швеция")},
	{"YX", "Y2", i18n.T("Norway", "Норвегия")},
	{"Y3", "Y5", i18n.T("Belarus", "Беларусь")},
	{"Y6", "Y0", i18n.T("Ukraine", "Украина")},
	{"ZA", "ZR", i18n.T("Italy", "Италия")},
	{"ZX", "Z2", i18n.T("Slovenia", "Словения")},
	{"Z3", "Z5", i18n.T("Lithuania", "Литва")},
	{"Z6", "Z0", i18n.T("Russia", "Россия")},
	{"1A", "10", i18n.T("United States", "США")},
	{"2A", "20", i18n.T("Canada", "Канада")},
	{"3A", "3W", i18n.T("Mexico", "Мексика")},
	{"4A", "40", i18n.T("United States", "США")},
	{"5A", "50", i18n.T("United States", "США")},
	{"6A", "6W", i18n.T("Australia", "Австралия")},
	{"7A", "7E", i18n.T("New Zealand", "Новая Зеландия")},
	{"8A", "8E", i18n.T("Argentina", "Аргентина")},
	{"8F", "8K", i18n.T("Chile", "Чили")},
	{"8L", "8R", i18n.T("Ecuador", "Эквадор")},
	{"8S", "8W", i18n.T("Peru", "Перу")},
	{"8X", "82", i18n.T("Venezuela", "Венесуэла")},
	{"9A", "9E", i18n.T("Brazil", "Бразилия")},
	{"9F", "9J", i18n.T("Colombia", "Колумбия")},
	{"9S", "9W", i18n.T("Uruguay", "Уругвай")},
	{"93", "99", i18n.T("Brazil", "Бразилия")},
}

// Country returns the region and the country of the first two VIN
// characters (country is nil when the allocation is not in the table).
func Country(prefix string) (region, country i18n.Text) {
	if len(prefix) < 1 {
		return nil, nil
	}
	region = regionOf(prefix[0])
	if len(prefix) < 2 {
		return region, nil
	}
	pos := strings.IndexByte(order, prefix[1])
	if pos < 0 {
		return region, nil
	}
	for _, a := range allocations {
		if a.from[0] != prefix[0] {
			continue
		}
		lo, hi := strings.IndexByte(order, a.from[1]), strings.IndexByte(order, a.to[1])
		if pos >= lo && pos <= hi {
			return region, a.name
		}
	}
	return region, nil
}
