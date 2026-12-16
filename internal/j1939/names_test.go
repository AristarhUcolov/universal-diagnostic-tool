package j1939

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestNameTable checks every line of the SPN name table: the loader
// skips lines it cannot read, so a typo would silently lose a name.
func TestNameTable(t *testing.T) {
	data, err := namesFS.ReadFile("data/spn-names.txt")
	if err != nil {
		t.Fatal(err)
	}
	cyrillic := regexp.MustCompile(`\p{Cyrillic}`)
	seen := map[uint64]int{}
	for i, line := range strings.Split(string(data), "\n") {
		n := i + 1
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) != 3 {
			t.Errorf("line %d: want \"SPN | English | Russian\", got %q", n, line)
			continue
		}
		spn, err := strconv.ParseUint(strings.TrimSpace(parts[0]), 10, 32)
		if err != nil || spn > 0x7FFFF {
			t.Errorf("line %d: %q is not an SPN (0..524287)", n, parts[0])
		}
		en, ru := strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
		if en == "" || ru == "" || !cyrillic.MatchString(ru) {
			t.Errorf("line %d: SPN %d needs an English and a Russian name", n, spn)
		}
		if prev, dup := seen[spn]; dup {
			t.Errorf("line %d: SPN %d is already named on line %d", n, spn, prev)
		}
		seen[spn] = n
	}
	if name, ok := SPNNameKnown(190); !ok || name.Empty() {
		t.Error("SPN 190 (engine speed) must be named")
	}
}
