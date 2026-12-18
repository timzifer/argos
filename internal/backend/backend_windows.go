//go:build windows

package backend

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	wtsapi32 = windows.NewLazySystemDLL("wtsapi32.dll")

	procRegisterClassExW                 = user32.NewProc("RegisterClassExW")
	procCreateWindowExW                  = user32.NewProc("CreateWindowExW")
	procDestroyWindow                    = user32.NewProc("DestroyWindow")
	procDefWindowProcW                   = user32.NewProc("DefWindowProcW")
	procGetMessageW                      = user32.NewProc("GetMessageW")
	procTranslateMessage                 = user32.NewProc("TranslateMessage")
	procDispatchMessageW                 = user32.NewProc("DispatchMessageW")
	procPostMessageW                     = user32.NewProc("PostMessageW")
	procSendMessageW                     = user32.NewProc("SendMessageW")
	procPostQuitMessage                  = user32.NewProc("PostQuitMessage")
	procSetTimer                         = user32.NewProc("SetTimer")
	procKillTimer                        = user32.NewProc("KillTimer")
	procSystemParametersInfoW            = user32.NewProc("SystemParametersInfoW")
	procRegisterPowerSettingNotification = user32.NewProc("RegisterPowerSettingNotification")
	procUnregisterPowerSettingNotif      = user32.NewProc("UnregisterPowerSettingNotification")
	procWTSRegisterSessionNotification   = wtsapi32.NewProc("WTSRegisterSessionNotification")
	procWTSUnRegisterSessionNotification = wtsapi32.NewProc("WTSUnRegisterSessionNotification")
)

const (
	wmDestroy             = 0x0002
	wmTimer               = 0x0113
	wmPowerBroadcast      = 0x0218
	wmWTSSessionChange    = 0x02B1
	wmApp                 = 0x8000
	wmStop                = wmApp + 1
	pbtAPMSuspend         = 0x0004
	pbtAPMResumeAuto      = 0x0012
	pbtPowerSettingChange = 0x8013
	wtsSessionLock        = 0x7
	wtsSessionUnlock      = 0x8
	notifyForThisSession  = 0
	deviceNotifyWindow    = 0
	spiGetScreenSaverRun  = 0x0072

	timerScreenSaver = 1
	timerWTSRetry    = 2
	screenSaverPoll  = 2000 // ms
	wtsRetry         = 5000 // ms
)

// GUID_CONSOLE_DISPLAY_STATE: 0 off, 1 on, 2 dimmed.
var guidConsoleDisplayState = windows.GUID{
	Data1: 0x6FE69556, Data2: 0x704A, Data3: 0x47A0,
	Data4: [8]byte{0x8F, 0x24, 0xC2, 0x8D, 0x93, 0x6F, 0xDA, 0x47},
}

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

type msg struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
	private uint32
}

// powerBroadcastSetting is POWERBROADCAST_SETTING with a DWORD of data.
type powerBroadcastSetting struct {
	setting windows.GUID
	length  uint32
	data    uint32
}

// Supports reports what Windows can report: everything.
func Supports(k Kind) bool { return k >= SystemSleep && k <= ScreenSaverStop }

var (
	classOnce sync.Once
	classErr  error
	className *uint16
	instance  windows.Handle

	// watches maps each hidden window to its state. The window procedure
	// is one callback for the process (callbacks are never freed).
	winMu   sync.Mutex
	watches = map[windows.HWND]*watch{}
)

// watch is the state of one hidden window. Only its thread touches it.
type watch struct {
	emit          func(Kind)
	display       uintptr // power setting registration
	displaySeen   bool    // the initial display state was reported
	wtsRegistered bool
	saverRunning  bool
}

func registerClass() error {
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		return fmt.Errorf("GetModuleHandleEx: %w", err)
	}
	className = windows.StringToUTF16Ptr("ArgosWatcher")
	wc := wndClassEx{
		wndProc:   windows.NewCallback(wndProc),
		instance:  instance,
		className: className,
	}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		// A second copy of argos in the process registered the name
		// already; its window procedure would get our messages.
		return fmt.Errorf("RegisterClassExW: %w", err)
	}
	return nil
}

// Start creates a hidden top-level window on a locked thread of its own and
// pumps its messages there. A top-level window rather than a message-only
// one, because only top-level windows receive broadcast messages such as
// WM_POWERBROADCAST.
func Start(emit func(Kind)) (stop func(), err error) {
	classOnce.Do(func() { classErr = registerClass() })
	if classErr != nil {
		return nil, classErr
	}
	ready := make(chan error, 1)
	done := make(chan struct{})
	var hwnd windows.HWND
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		h, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), 0, 0,
			0, 0, 0, 0, 0, 0, uintptr(instance), 0)
		if h == 0 {
			ready <- fmt.Errorf("CreateWindowExW: %w", err)
			return
		}
		hwnd = windows.HWND(h)
		w := &watch{emit: emit}
		winMu.Lock()
		watches[hwnd] = w
		winMu.Unlock()
		w.subscribe(hwnd)
		ready <- nil

		var m msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 { // WM_QUIT or an error
				break
			}
			call(procTranslateMessage, uintptr(unsafe.Pointer(&m)))
			call(procDispatchMessageW, uintptr(unsafe.Pointer(&m)))
		}
	}()
	if err := <-ready; err != nil {
		<-done
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			call(procPostMessageW, uintptr(hwnd), wmStop, 0, 0)
			<-done
		})
	}, nil
}

func (w *watch) subscribe(hwnd windows.HWND) {
	if r, _, _ := procRegisterPowerSettingNotification.Call(uintptr(hwnd),
		uintptr(unsafe.Pointer(&guidConsoleDisplayState)), deviceNotifyWindow); r != 0 {
		w.display = r
	}
	w.registerWTS(hwnd)
	w.saverRunning = screenSaverRunning()
	call(procSetTimer, uintptr(hwnd), timerScreenSaver, screenSaverPoll, 0)
}

// registerWTS subscribes to session changes. Early in a boot the Terminal
// Services may not run yet; then it retries on a timer.
func (w *watch) registerWTS(hwnd windows.HWND) {
	r, _, _ := procWTSRegisterSessionNotification.Call(uintptr(hwnd), notifyForThisSession)
	w.wtsRegistered = r != 0
	if w.wtsRegistered {
		call(procKillTimer, uintptr(hwnd), timerWTSRetry)
	} else {
		call(procSetTimer, uintptr(hwnd), timerWTSRetry, wtsRetry, 0)
	}
}

func (w *watch) unsubscribe(hwnd windows.HWND) {
	call(procKillTimer, uintptr(hwnd), timerScreenSaver)
	call(procKillTimer, uintptr(hwnd), timerWTSRetry)
	if w.wtsRegistered {
		call(procWTSUnRegisterSessionNotification, uintptr(hwnd))
	}
	if w.display != 0 {
		call(procUnregisterPowerSettingNotif, w.display)
	}
}

func screenSaverRunning() bool {
	var running int32
	r, _, _ := procSystemParametersInfoW.Call(spiGetScreenSaverRun, 0, uintptr(unsafe.Pointer(&running)), 0)
	return r != 0 && running != 0
}

func wndProc(hwnd windows.HWND, message uint32, wParam, lParam uintptr) uintptr {
	winMu.Lock()
	w := watches[hwnd]
	winMu.Unlock()
	if w == nil {
		r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(message), wParam, lParam)
		return r
	}
	switch message {
	case wmPowerBroadcast:
		switch wParam {
		case pbtAPMSuspend:
			w.emit(SystemSleep)
		case pbtAPMResumeAuto: // always sent on resume, RESUMESUSPEND only with user input
			w.emit(SystemWake)
		case pbtPowerSettingChange:
			// lParam points to a POWERBROADCAST_SETTING owned by the sender.
			w.powerSetting(*(**powerBroadcastSetting)(unsafe.Pointer(&lParam)))
		}
		return 1
	case wmWTSSessionChange:
		switch wParam {
		case wtsSessionLock:
			w.emit(SessionLock)
		case wtsSessionUnlock:
			w.emit(SessionUnlock)
		}
		return 0
	case wmTimer:
		switch wParam {
		case timerScreenSaver:
			if running := screenSaverRunning(); running != w.saverRunning {
				w.saverRunning = running
				if running {
					w.emit(ScreenSaverStart)
				} else {
					w.emit(ScreenSaverStop)
				}
			}
		case timerWTSRetry:
			w.registerWTS(hwnd)
		}
		return 0
	case wmStop:
		w.unsubscribe(hwnd)
		call(procDestroyWindow, uintptr(hwnd))
		return 0
	case wmDestroy:
		winMu.Lock()
		delete(watches, hwnd)
		winMu.Unlock()
		call(procPostQuitMessage, 0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(message), wParam, lParam)
	return r
}

// powerSetting handles the display state. Windows reports the current
// state right after the registration; that is not a change and is skipped.
func (w *watch) powerSetting(s *powerBroadcastSetting) {
	if s == nil || s.setting != guidConsoleDisplayState || s.length < 4 {
		return
	}
	if !w.displaySeen {
		w.displaySeen = true
		return
	}
	switch s.data {
	case 0:
		w.emit(DisplaySleep)
	case 1:
		w.emit(DisplayWake)
	} // 2, dimmed: neither
}

// call calls p where neither result matters: cleanup and message passing
// whose failure leaves nothing to do.
func call(p *windows.LazyProc, args ...uintptr) uintptr {
	r, _, _ := p.Call(args...)
	return r
}
