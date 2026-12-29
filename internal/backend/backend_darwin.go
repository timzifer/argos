//go:build darwin

package backend

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	pobjc "github.com/ebitengine/purego/objc"

	objc "github.com/timzifer/go-objc"
)

const (
	appKitPath     = "/System/Library/Frameworks/AppKit.framework/AppKit"
	foundationPath = "/System/Library/Frameworks/Foundation.framework/Foundation"

	// NSNotificationSuspensionBehaviorDeliverImmediately: AppKit suspends
	// distributed notifications while the application is inactive, and a
	// tray or background application is inactive nearly all the time.
	deliverImmediately = 4
)

// workspaceNotes are NSWorkspace's notifications, by the name of the AppKit
// constant that holds the notification name.
var workspaceNotes = []struct {
	symbol string
	kind   Kind
}{
	{"NSWorkspaceWillSleepNotification", SystemSleep},
	{"NSWorkspaceDidWakeNotification", SystemWake},
	{"NSWorkspaceScreensDidSleepNotification", DisplaySleep},
	{"NSWorkspaceScreensDidWakeNotification", DisplayWake},
	// Fast user switching hides the session like a lock does.
	{"NSWorkspaceSessionDidResignActiveNotification", SessionLock},
	{"NSWorkspaceSessionDidBecomeActiveNotification", SessionUnlock},
}

// distributedNotes are the system's distributed notifications for the
// screen lock and the screen saver. Tests replace them with names of their
// own, so they do not announce a lock to every application on the Mac.
var distributedNotes = []struct {
	name string
	kind Kind
}{
	{"com.apple.screenIsLocked", SessionLock},
	{"com.apple.screenIsUnlocked", SessionUnlock},
	{"com.apple.screensaver.didstart", ScreenSaverStart},
	{"com.apple.screensaver.didstop", ScreenSaverStop},
}

// Supports reports what macOS can report: everything.
func Supports(k Kind) bool { return k >= SystemSleep && k <= ScreenSaverStop }

var (
	setupOnce sync.Once
	setupErr  error
	class     pobjc.Class
	selNotify pobjc.SEL
	noteNames map[string]pobjc.ID // workspace constant → NSString

	// observers maps each observer object to its kind and emit function.
	// The callback holds mu while it emits, so after stop has removed an
	// observer, its emit is no longer called.
	mu        sync.Mutex
	observers = map[pobjc.ID]observer{}
)

type observer struct {
	kind Kind
	emit func(Kind)
}

func setup() error {
	if err := symbols.Resolve("argos", foundationPath, appKitPath); err != nil {
		return err
	}
	lib, err := purego.Dlopen(appKitPath, purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		return fmt.Errorf("argos: loading AppKit: %w", err)
	}
	noteNames = map[string]pobjc.ID{}
	for _, n := range workspaceNotes {
		addr, err := purego.Dlsym(lib, n.symbol)
		if err != nil {
			return fmt.Errorf("argos: resolving %s: %w", n.symbol, err)
		}
		// The symbol is an NSString *const: addr points to the pointer.
		noteNames[n.symbol] = **(**pobjc.ID)(unsafe.Pointer(&addr))
	}

	// One class with one method serves every observer: a single purego
	// callback slot for the life of the process.
	selNotify = pobjc.RegisterName("argosNotify:")
	class, err = objc.RegisterClass(objc.ClassDef{
		Name:  uniqueClassName("ArgosObserver"),
		Super: ClsNSObject,
		Methods: []pobjc.MethodDef{{Cmd: selNotify, Fn: func(self pobjc.ID, _ pobjc.SEL, _ pobjc.ID) {
			mu.Lock()
			defer mu.Unlock()
			if o, ok := observers[self]; ok {
				o.emit(o.kind)
			}
		}}},
	})
	return err
}

// uniqueClassName returns base, or base with a numeric suffix when another
// copy of argos in the process registered base already.
func uniqueClassName(base string) string {
	name := base
	for i := 2; pobjc.GetClass(name) != 0; i++ {
		name = fmt.Sprintf("%s%d", base, i)
	}
	return name
}

// Start subscribes to NSWorkspace's and the distributed notification
// center's notifications. They are posted on the main thread, so they
// arrive while something drives the main run loop.
func Start(emit func(Kind)) (stop func(), err error) {
	setupOnce.Do(func() { setupErr = setup() })
	if setupErr != nil {
		return nil, setupErr
	}

	type sub struct{ center, obs pobjc.ID }
	var subs []sub
	objc.WithPool(func() {
		ws := pobjc.ID(ClsNSWorkspace).Send(SelSharedWorkspace).Send(SelNotificationCenter)
		dist := pobjc.ID(ClsNSDistributedNotificationCenter).Send(SelDefaultCenter)
		add := func(k Kind) pobjc.ID {
			obs := pobjc.ID(class).Send(SelAlloc).Send(SelInit)
			mu.Lock()
			observers[obs] = observer{kind: k, emit: emit}
			mu.Unlock()
			return obs
		}
		for _, n := range workspaceNotes {
			obs := add(n.kind)
			ws.Send(SelAddObserverSelectorNameObject, obs, selNotify, noteNames[n.symbol], pobjc.ID(0))
			subs = append(subs, sub{ws, obs})
		}
		for _, n := range distributedNotes {
			obs := add(n.kind)
			dist.Send(SelAddObserverSelectorNameObjectSuspensionBehavior,
				obs, selNotify, objc.NSString(n.name), pobjc.ID(0), uint(deliverImmediately))
			subs = append(subs, sub{dist, obs})
		}
	})

	var once sync.Once
	return func() {
		once.Do(func() {
			objc.WithPool(func() {
				for _, s := range subs {
					s.center.Send(SelRemoveObserver, s.obs)
					mu.Lock()
					delete(observers, s.obs)
					mu.Unlock()
					s.obs.Send(SelRelease)
				}
			})
		})
	}, nil
}
