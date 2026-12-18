//go:build windows

package backend

import (
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// send delivers a message to the running watcher's window and waits until
// it was handled, as Windows itself would.
func send(t *testing.T, message uint32, wParam, lParam uintptr) {
	t.Helper()
	winMu.Lock()
	var hwnd windows.HWND
	for h := range watches {
		hwnd = h
	}
	winMu.Unlock()
	if hwnd == 0 {
		t.Fatal("no watcher window")
	}
	call(procSendMessageW, uintptr(hwnd), uintptr(message), wParam, lParam)
}

func expect(t *testing.T, ch <-chan Kind, want Kind) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("got kind %d, want %d", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("kind %d never arrived", want)
	}
}

func expectNothing(t *testing.T, ch <-chan Kind) {
	t.Helper()
	select {
	case got := <-ch:
		t.Fatalf("unexpected kind %d", got)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestWindowMessages(t *testing.T) {
	ch := make(chan Kind, 32)
	stop, err := Start(func(k Kind) { ch <- k })
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	send(t, wmPowerBroadcast, pbtAPMSuspend, 0)
	expect(t, ch, SystemSleep)
	send(t, wmPowerBroadcast, pbtAPMResumeAuto, 0)
	expect(t, ch, SystemWake)
	send(t, wmPowerBroadcast, 0x0007, 0) // PBT_APMRESUMESUSPEND: follows RESUMEAUTOMATIC
	expectNothing(t, ch)

	send(t, wmWTSSessionChange, wtsSessionLock, 0)
	expect(t, ch, SessionLock)
	send(t, wmWTSSessionChange, wtsSessionUnlock, 0)
	expect(t, ch, SessionUnlock)

	display := func(state uint32) {
		s := powerBroadcastSetting{setting: guidConsoleDisplayState, length: 4, data: state}
		send(t, wmPowerBroadcast, pbtPowerSettingChange, uintptr(unsafe.Pointer(&s)))
	}
	// Windows reports the current display state right after the
	// registration, and argos skips that report. Whether it was handled
	// yet is up to Windows: report "on" ourselves and forget what came.
	display(1)
	time.Sleep(100 * time.Millisecond)
	for len(ch) > 0 {
		<-ch
	}
	display(0)
	expect(t, ch, DisplaySleep)
	display(2) // dimmed
	expectNothing(t, ch)
	display(1)
	expect(t, ch, DisplayWake)
}

func TestStopEndsDelivery(t *testing.T) {
	ch := make(chan Kind, 8)
	stop, err := Start(func(k Kind) { ch <- k })
	if err != nil {
		t.Fatal(err)
	}
	stop()
	stop()
	winMu.Lock()
	n := len(watches)
	winMu.Unlock()
	if n != 0 {
		t.Fatalf("%d windows left after stop", n)
	}
	// Start again: the class is registered once per process.
	stop, err = Start(func(k Kind) { ch <- k })
	if err != nil {
		t.Fatal(err)
	}
	stop()
}
