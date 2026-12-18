// Package backend connects to the platform's notifications. Each platform
// file provides:
//
//	Start(emit func(Kind)) (stop func(), err error)
//	Supports(k Kind) bool
//
// emit may be called from any thread, must not block, and may report the
// same state twice in a row: argos drops repeats. stop releases everything
// Start acquired and returns once emit is no longer called.
package backend

// Kind mirrors argos.Kind; the values must stay identical.
type Kind uint8

// The kinds, numbered like argos.Kind.
const (
	SystemSleep Kind = iota + 1
	SystemWake
	DisplaySleep
	DisplayWake
	SessionLock
	SessionUnlock
	ScreenSaverStart
	ScreenSaverStop
)
