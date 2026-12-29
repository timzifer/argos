// Package argos reports when the system goes to sleep and wakes up, when the
// displays turn off and on, when the session is locked and unlocked and when
// the screen saver starts and stops, on macOS, Windows and Linux, without cgo.
//
//	w, err := argos.Watch() // every kind this platform supports
//	if err != nil { ... }
//	defer w.Close()
//	for ev := range w.Events() {
//		switch ev.Kind {
//		case argos.SystemSleep: ...
//		case argos.SessionUnlock: ...
//		}
//	}
//
// Events of a pair alternate: argos never reports two SessionLock in a row,
// even when the system announces a lock twice (a screen lock followed by a
// fast user switch on macOS, two screen saver services on Linux). The first
// event of a pair can be either one, since argos does not guess the state
// that held before Watch.
//
// Events are delivered in order on a channel that never drops an event and
// never blocks the system's notification thread: a slow reader delays only
// itself. Every Watcher gets every event of its kinds.
//
// # macOS
//
// The events come from NSWorkspace and NSDistributedNotificationCenter, both
// delivered on the main run loop. argos does not drive the loop itself: it
// relies on github.com/timzifer/go-macapp, which decides who does
// (macapp/mainthread.Run, a host toolkit such as Fyne or Wails, or a host
// pump). Watch works in any order with that, before or after the loop
// starts; events arrive once it runs.
//
// # Windows
//
// argos runs a hidden window on a thread of its own for WM_POWERBROADCAST
// (sleep, wake, display state) and WM_WTSSESSION_CHANGE (lock, unlock).
// Windows has no screen saver notification; argos polls
// SPI_GETSCREENSAVERRUNNING every two seconds while any Watcher is open.
//
// # Linux
//
// argos listens on D-Bus: systemd-logind on the system bus for sleep, wake
// (PrepareForSleep) and the session's LockedHint, org.freedesktop.ScreenSaver
// and org.gnome.ScreenSaver on the session bus for the screen saver, and
// GNOME Mutter's PowerSaveMode for the displays. Services that are missing
// are skipped: on a desktop whose screen locker does not set LockedHint, lock
// events do not arrive.
package argos

import (
	"errors"
	"fmt"
	"time"
)

// Kind is what happened.
type Kind uint8

// The kinds of events, in pairs.
const (
	// SystemSleep: the system is about to sleep.
	SystemSleep Kind = iota + 1
	// SystemWake: the system woke from sleep.
	SystemWake
	// DisplaySleep: the displays turned off.
	DisplaySleep
	// DisplayWake: the displays turned on.
	DisplayWake
	// SessionLock: the user's session was locked, or (macOS) switched away
	// from by fast user switching.
	SessionLock
	// SessionUnlock: the session was unlocked, or switched back to.
	SessionUnlock
	// ScreenSaverStart: the screen saver started.
	ScreenSaverStart
	// ScreenSaverStop: the screen saver stopped.
	ScreenSaverStop

	kindEnd
)

var kindNames = [...]string{
	SystemSleep:      "SystemSleep",
	SystemWake:       "SystemWake",
	DisplaySleep:     "DisplaySleep",
	DisplayWake:      "DisplayWake",
	SessionLock:      "SessionLock",
	SessionUnlock:    "SessionUnlock",
	ScreenSaverStart: "ScreenSaverStart",
	ScreenSaverStop:  "ScreenSaverStop",
}

func (k Kind) String() string {
	if k > 0 && k < kindEnd {
		return kindNames[k]
	}
	return fmt.Sprintf("Kind(%d)", uint8(k))
}

// valid reports whether k is one of the constants above.
func (k Kind) valid() bool { return k > 0 && k < kindEnd }

// pair returns the index of k's pair: sleep/wake, display, lock, screen saver.
func (k Kind) pair() int { return int(k-1) / 2 }

// Kinds lists every kind, supported on this platform or not.
func Kinds() []Kind {
	ks := make([]Kind, 0, kindEnd-1)
	for k := Kind(1); k < kindEnd; k++ {
		ks = append(ks, k)
	}
	return ks
}

// Event is one change of state.
type Event struct {
	Kind Kind
	// Time is when argos received the notification from the system.
	Time time.Time
}

func (e Event) String() string { return e.Kind.String() + " at " + e.Time.Format(time.RFC3339Nano) }

var (
	// ErrUnsupported is returned by Watch for a kind this platform cannot
	// report at all (see Supported).
	ErrUnsupported = errors.New("argos: not supported on this platform")
	// ErrInvalidKind is returned by Watch for a value that is not a Kind.
	ErrInvalidKind = errors.New("argos: invalid kind")
)

// Supported reports whether this platform can report k at all. Whether it
// does at run time can depend on more (Linux: the desktop's services).
func Supported(k Kind) bool {
	return k.valid() && platformSupports(k)
}
