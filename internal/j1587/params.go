package j1587

import (
	"fmt"
	"math"
)

// Live tells how to read a parameter as a number (SAE J1587 appendix A).
// The length follows from the PID; values are sent least significant
// byte first. Temperatures come in degrees Fahrenheit and are shown in
// degrees Celsius.
type Live struct {
	PID    int
	Signed bool
	Scale  float64 // per bit, in Unit (in °F when F is set)
	F      bool
	Unit   string
	Min    float64
	Max    float64
	Group  string
}

// ParamID returns the program-wide parameter id.
func (l *Live) ParamID() string { return fmt.Sprintf("j1587.pid%d", l.PID) }

// Decode converts the data of the parameter.
func (l *Live) Decode(data []byte) (float64, bool) {
	if len(data) == 0 || len(data) > 4 {
		return 0, false
	}
	var raw uint32
	for i := len(data) - 1; i >= 0; i-- {
		raw = raw<<8 | uint32(data[i])
	}
	v := float64(raw)
	if l.Signed {
		bits := uint(8 * len(data))
		if raw&(1<<(bits-1)) != 0 {
			v -= math.Ldexp(1, int(bits))
		}
	}
	v *= l.Scale
	if l.F {
		v = (v - 32) * 5 / 9
	}
	return v, true
}

// fuel rate: 16.428e-6 l/s per bit, shown in l/h.
const fuelRatePerBit = 16.428e-6 * 3600

// LiveParams are the parameters offered as live data: the common ones of
// engines, transmissions and brake controllers.
var LiveParams = []Live{
	{PID: 190, Scale: 0.25, Unit: "rpm", Max: 3000, Group: "engine"},
	{PID: 84, Scale: 0.805, Unit: "km/h", Max: 150, Group: "vehicle"},
	{PID: 91, Scale: 0.4, Unit: "%", Max: 100, Group: "engine"},
	{PID: 92, Scale: 0.5, Unit: "%", Max: 125, Group: "engine"},
	{PID: 51, Scale: 0.4, Unit: "%", Max: 100, Group: "engine"},
	{PID: 110, Scale: 1, F: true, Unit: "°C", Min: -18, Max: 124, Group: "temperature"},
	{PID: 175, Signed: true, Scale: 0.25, F: true, Unit: "°C", Min: -40, Max: 150, Group: "temperature"},
	{PID: 174, Signed: true, Scale: 0.25, F: true, Unit: "°C", Min: -40, Max: 120, Group: "temperature"},
	{PID: 105, Scale: 1, F: true, Unit: "°C", Min: -18, Max: 124, Group: "temperature"},
	{PID: 52, Scale: 1, F: true, Unit: "°C", Min: -18, Max: 124, Group: "temperature"},
	{PID: 171, Signed: true, Scale: 0.25, F: true, Unit: "°C", Min: -40, Max: 60, Group: "temperature"},
	{PID: 173, Signed: true, Scale: 0.25, F: true, Unit: "°C", Min: 0, Max: 800, Group: "temperature"},
	{PID: 177, Signed: true, Scale: 0.25, F: true, Unit: "°C", Min: -40, Max: 150, Group: "transmission"},
	{PID: 21, Signed: true, Scale: 2.5, F: true, Unit: "°C", Min: -40, Max: 125, Group: "temperature"},
	{PID: 100, Scale: 3.45, Unit: "kPa", Max: 700, Group: "engine"},
	{PID: 94, Scale: 3.45, Unit: "kPa", Max: 879, Group: "fuel"},
	{PID: 102, Scale: 0.862, Unit: "kPa", Max: 220, Group: "air"},
	{PID: 108, Scale: 0.431, Unit: "kPa", Max: 110, Group: "air"},
	{PID: 98, Scale: 0.5, Unit: "%", Max: 100, Group: "engine"},
	{PID: 111, Scale: 0.5, Unit: "%", Max: 100, Group: "engine"},
	{PID: 96, Scale: 0.5, Unit: "%", Max: 100, Group: "fuel"},
	{PID: 183, Scale: fuelRatePerBit, Unit: "l/h", Max: 150, Group: "fuel"},
	{PID: 184, Scale: 1.66072e-3, Unit: "km/l", Max: 20, Group: "fuel"},
	{PID: 185, Scale: 1.66072e-3, Unit: "km/l", Max: 20, Group: "fuel"},
	{PID: 168, Scale: 0.05, Unit: "V", Max: 32, Group: "electrical"},
	{PID: 158, Scale: 0.05, Unit: "V", Max: 32, Group: "electrical"},
	{PID: 167, Scale: 0.05, Unit: "V", Max: 32, Group: "electrical"},
	{PID: 117, Scale: 4.14, Unit: "kPa", Max: 1055, Group: "vehicle"},
	{PID: 118, Scale: 4.14, Unit: "kPa", Max: 1055, Group: "vehicle"},
	{PID: 86, Scale: 0.805, Unit: "km/h", Max: 150, Group: "vehicle"},
	{PID: 122, Scale: 0.5, Unit: "%", Max: 100, Group: "engine"},
	{PID: 27, Scale: 0.5, Unit: "%", Max: 100, Group: "engine"},
	{PID: 191, Scale: 0.25, Unit: "rpm", Max: 4000, Group: "transmission"},
	{PID: 245, Scale: 0.161, Unit: "km", Max: 5e6, Group: "status"},
	{PID: 244, Scale: 0.16, Unit: "km", Max: 1e5, Group: "status"},
	{PID: 247, Scale: 0.05, Unit: "h", Max: 1e5, Group: "status"},
	{PID: 246, Scale: 0.05, Unit: "h", Max: 1e5, Group: "status"},
	{PID: 235, Scale: 0.05, Unit: "h", Max: 1e5, Group: "status"},
	{PID: 250, Scale: 0.473, Unit: "l", Max: 1e7, Group: "fuel"},
	{PID: 236, Scale: 0.473, Unit: "l", Max: 1e7, Group: "fuel"},
}

// LiveByPID finds the live data entry of a parameter.
func LiveByPID(pid int) *Live {
	for i := range LiveParams {
		if LiveParams[i].PID == pid {
			return &LiveParams[i]
		}
	}
	return nil
}
