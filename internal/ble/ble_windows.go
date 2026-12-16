//go:build windows

package ble

import (
	"runtime"
	"sync"

	"tinygo.org/x/bluetooth"
)

var (
	mtaMu sync.Mutex
	mtaOK bool
)

// enable joins the Windows Runtime's multithreaded apartment on a thread
// of its own that stays alive (and the apartment with it): the window's
// thread belongs to WebView2's single-threaded apartment. A failure (the
// radio switched off) is not remembered: the next connection tries again.
func enable(a *bluetooth.Adapter) error {
	mtaMu.Lock()
	defer mtaMu.Unlock()
	if mtaOK {
		return nil
	}
	ch := make(chan error)
	go func() {
		runtime.LockOSThread()
		err := a.Enable()
		ch <- err
		if err == nil {
			select {} // keep the thread, and the apartment, alive
		}
		// On failure the goroutine ends and its locked thread with it.
	}()
	if err := <-ch; err != nil {
		return err
	}
	mtaOK = true
	return nil
}

// WinRT characteristic property flags.
const (
	propWriteWithoutResponse = 0x04
	propWrite                = 0x08
	propNotify               = 0x10
)

// byProperties picks a notifying and a writable characteristic.
func byProperties(chars []bluetooth.DeviceCharacteristic) (notify, write bluetooth.DeviceCharacteristic, ok bool) {
	n, w := -1, -1
	for i, c := range chars {
		p := c.Properties()
		if n < 0 && p&propNotify != 0 {
			n = i
		}
		if w < 0 && p&(propWrite|propWriteWithoutResponse) != 0 {
			w = i
		}
	}
	if n < 0 || w < 0 {
		return notify, write, false
	}
	return chars[n], chars[w], true
}
