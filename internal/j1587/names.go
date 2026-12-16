package j1587

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/AristarhUcolov/universal-diagnostic-tool/internal/i18n"
)

// ids.txt holds the names of the standard's tables: message identifiers,
// parameters, subsystems (per unit) and failure modes, in English and
// Russian, so that they can be checked against the standard without Go.
//
//go:embed ids.txt
var idsText string

type tables struct {
	mid map[int]i18n.Text
	pid map[int]i18n.Text
	fmi map[int]i18n.Text
	// sid holds the subsystems of each unit; key 0 the ones common to
	// all units.
	sid map[int]map[int]i18n.Text
}

var (
	tablesOnce sync.Once
	tab        tables
)

func load() *tables {
	tablesOnce.Do(func() {
		tab = tables{mid: map[int]i18n.Text{}, pid: map[int]i18n.Text{}, fmi: map[int]i18n.Text{}, sid: map[int]map[int]i18n.Text{}}
		for _, line := range strings.Split(idsText, "\n") {
			line = strings.TrimRight(line, "\r")
			if line == "" || line[0] == '#' {
				continue
			}
			en, ru, _ := strings.Cut(line, " | ")
			kind, rest, _ := strings.Cut(en, " ")
			var units []int
			if kind == "S" {
				var group string
				group, rest, _ = strings.Cut(rest, " ")
				if group == "*" {
					units = []int{0}
				}
				for _, u := range strings.Split(group, ",") {
					if n, err := strconv.Atoi(u); err == nil {
						units = append(units, n)
					}
				}
			}
			num, name, _ := strings.Cut(rest, " ")
			n, err := strconv.Atoi(num)
			if err != nil || name == "" {
				continue
			}
			if ru == "" {
				ru = name
			}
			t := i18n.T(name, ru)
			switch kind {
			case "M":
				tab.mid[n] = t
			case "P":
				tab.pid[n] = t
			case "F":
				tab.fmi[n] = t
			case "S":
				for _, u := range units {
					if tab.sid[u] == nil {
						tab.sid[u] = map[int]i18n.Text{}
					}
					tab.sid[u][n] = t
				}
			}
		}
	})
	return &tab
}

// MIDName names a unit by its message identifier.
func MIDName(mid byte) i18n.Text {
	if t, ok := load().mid[int(mid)]; ok {
		return t
	}
	return i18n.T(fmt.Sprintf("Unit MID %d", mid), fmt.Sprintf("Блок MID %d", mid))
}

// PIDName names a parameter (0-511).
func PIDName(pid int) i18n.Text {
	if t, ok := load().pid[pid]; ok {
		return t
	}
	return i18n.T(fmt.Sprintf("Parameter PID %d", pid), fmt.Sprintf("Параметр PID %d", pid))
}

// PIDKnown tells whether the standard names a parameter.
func PIDKnown(pid int) bool {
	_, ok := load().pid[pid]
	return ok
}

// SIDName names a subsystem of a unit: SIDs 1-150 belong to the kind of
// unit (an engine's SID 1 is the injector of cylinder 1, a brake
// controller's the left wheel sensor of axle 1), the rest are common.
// ok is false when the standard does not name it: the manufacturer's
// documentation does.
func SIDName(mid byte, sid int) (i18n.Text, bool) {
	t := load()
	if m := t.sid[int(mid)]; m != nil {
		if n, ok := m[sid]; ok {
			return n, true
		}
	}
	if n, ok := t.sid[0][sid]; ok {
		return n, true
	}
	return i18n.T(fmt.Sprintf("Subsystem SID %d", sid), fmt.Sprintf("Узел SID %d", sid)), false
}

// FMIName describes a failure mode (0-15).
func FMIName(fmi byte) i18n.Text {
	if t, ok := load().fmi[int(fmi)]; ok {
		return t
	}
	return i18n.T(fmt.Sprintf("failure mode %d", fmi), fmt.Sprintf("режим отказа %d", fmi))
}

// CodeName describes what a code points at: the parameter or the
// subsystem of the unit that reported it.
func CodeName(mid byte, c Code) (i18n.Text, bool) {
	if c.SID {
		return SIDName(mid, c.ID)
	}
	return PIDName(c.ID), PIDKnown(c.ID)
}
