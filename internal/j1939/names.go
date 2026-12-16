package j1939

import (
	"bufio"
	"embed"
	"strconv"
	"strings"
	"sync"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// The names of suspect parameters that appear in trouble codes live in a
// plain table, data/spn-names.txt ("SPN | English | Russian"), so that
// they can be checked and extended without Go.
//
//go:embed data/*.txt
var namesFS embed.FS

var (
	namesOnce sync.Once
	spnNames  map[uint32]i18n.Text
)

// loadNames reads the embedded SPN name table.
func loadNames() map[uint32]i18n.Text {
	namesOnce.Do(func() {
		spnNames = map[uint32]i18n.Text{}
		data, err := namesFS.ReadFile("data/spn-names.txt")
		if err != nil {
			return
		}
		sc := bufio.NewScanner(strings.NewReader(string(data)))
		for sc.Scan() {
			line := strings.TrimRight(sc.Text(), "\r")
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.Split(line, "|")
			if len(parts) != 3 {
				continue
			}
			n, err := strconv.ParseUint(strings.TrimSpace(parts[0]), 10, 32)
			if err != nil {
				continue
			}
			spnNames[uint32(n)] = i18n.T(strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2]))
		}
	})
	return spnNames
}

// SPNNameKnown returns the name of an SPN and whether it is known.
func SPNNameKnown(n uint32) (i18n.Text, bool) {
	if s := SPNByNumber(n); s != nil {
		return s.Name, true
	}
	if t, ok := extraSPNNames[n]; ok {
		return t, true
	}
	if t, ok := loadNames()[n]; ok {
		return t, true
	}
	return nil, false
}

// SPNCount is the number of SPNs the program can name.
func SPNCount() int {
	seen := map[uint32]bool{}
	for _, s := range SPNs {
		seen[s.SPN] = true
	}
	for n := range extraSPNNames {
		seen[n] = true
	}
	for n := range loadNames() {
		seen[n] = true
	}
	return len(seen)
}
