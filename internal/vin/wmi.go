package vin

import (
	"bufio"
	"embed"
	"strings"
	"sync"
)

// The manufacturer table is plain text, data/wmi.txt:
// "WMI | Manufacturer | kind", kind being car, light-truck, truck
// (heavy), moto, bus, trailer, agri or empty when the code covers
// several kinds. Six-
// character entries (WMI ending in 9 plus positions 12–14) name small
// manufacturers.
//
//go:embed data/wmi.txt
var dataFS embed.FS

type wmiEntry struct{ name, kind string }

var (
	wmiOnce sync.Once
	wmiTab  map[string]wmiEntry
)

func loadWMI() map[string]wmiEntry {
	wmiOnce.Do(func() {
		wmiTab = map[string]wmiEntry{}
		data, err := dataFS.ReadFile("data/wmi.txt")
		if err != nil {
			return
		}
		sc := bufio.NewScanner(strings.NewReader(string(data)))
		for sc.Scan() {
			line := strings.TrimRight(sc.Text(), "\r")
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			p := strings.Split(line, "|")
			if len(p) < 2 {
				continue
			}
			e := wmiEntry{name: strings.TrimSpace(p[1])}
			if len(p) > 2 {
				e.kind = strings.TrimSpace(p[2])
			}
			wmiTab[strings.ToUpper(strings.TrimSpace(p[0]))] = e
		}
	})
	return wmiTab
}

func lookupWMI(code string) (wmiEntry, bool) {
	e, ok := loadWMI()[code]
	return e, ok
}

// Manufacturers is the number of manufacturer codes known.
func Manufacturers() int { return len(loadWMI()) }
