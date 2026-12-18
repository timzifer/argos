//go:build linux

package backend

import (
	"errors"
	"fmt"
	"sync"

	"github.com/godbus/dbus/v5"
)

const (
	login1Dest      = "org.freedesktop.login1"
	login1Path      = dbus.ObjectPath("/org/freedesktop/login1")
	login1Manager   = "org.freedesktop.login1.Manager"
	login1Session   = "org.freedesktop.login1.Session"
	login1User      = "org.freedesktop.login1.User"
	propsIface      = "org.freedesktop.DBus.Properties"
	propsChanged    = "PropertiesChanged"
	mutterDisplay   = "org.gnome.Mutter.DisplayConfig"
	mutterPath      = dbus.ObjectPath("/org/gnome/Mutter/DisplayConfig")
	fdoScreenSaver  = "org.freedesktop.ScreenSaver"
	gnomeScreenSave = "org.gnome.ScreenSaver"
)

// Supports reports what Linux can report: everything, given the services
// (logind, a screen saver service, GNOME Mutter for the displays).
func Supports(k Kind) bool { return k >= SystemSleep && k <= ScreenSaverStop }

// Bus connections, replaceable by tests.
var (
	systemBus  = dbus.ConnectSystemBus
	sessionBus = dbus.ConnectSessionBus
)

// Start subscribes to logind on the system bus and to the screen saver and
// display services on the session bus. A bus or a service that is missing
// is skipped; Start fails only if neither bus can be reached.
func Start(emit func(Kind)) (stop func(), err error) {
	var conns []*dbus.Conn
	var errs []error

	if conn, err := systemBus(); err != nil {
		errs = append(errs, fmt.Errorf("system bus: %w", err))
	} else {
		conns = append(conns, conn)
		session := sessionPath(conn)
		rules := [][]dbus.MatchOption{{
			dbus.WithMatchObjectPath(login1Path),
			dbus.WithMatchInterface(login1Manager),
			dbus.WithMatchMember("PrepareForSleep"),
		}}
		if session != "" {
			rules = append(rules, []dbus.MatchOption{
				dbus.WithMatchObjectPath(session),
				dbus.WithMatchInterface(propsIface),
				dbus.WithMatchMember(propsChanged),
				dbus.WithMatchArg(0, login1Session),
			})
		}
		listen(conn, rules, func(s *dbus.Signal) {
			if k, ok := systemSignal(s, session); ok {
				emit(k)
			} else if s.Path == session && lockedHintInvalidated(s) {
				// The property changed without its value: ask for it.
				if v, err := conn.Object(login1Dest, session).GetProperty(login1Session + ".LockedHint"); err == nil {
					if locked, ok := v.Value().(bool); ok {
						emit(lockKind(locked))
					}
				}
			}
		})
	}

	if conn, err := sessionBus(); err != nil {
		errs = append(errs, fmt.Errorf("session bus: %w", err))
	} else {
		conns = append(conns, conn)
		listen(conn, [][]dbus.MatchOption{
			{dbus.WithMatchInterface(fdoScreenSaver), dbus.WithMatchMember("ActiveChanged")},
			{dbus.WithMatchInterface(gnomeScreenSave), dbus.WithMatchMember("ActiveChanged")},
			{
				dbus.WithMatchObjectPath(mutterPath),
				dbus.WithMatchInterface(propsIface),
				dbus.WithMatchMember(propsChanged),
				dbus.WithMatchArg(0, mutterDisplay),
			},
		}, func(s *dbus.Signal) {
			if k, ok := sessionSignal(s); ok {
				emit(k)
			}
		})
	}

	if len(conns) == 0 {
		return nil, errors.Join(errs...)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for _, c := range conns {
				_ = c.Close() // ends listen's goroutine
			}
		})
	}, nil
}

// listen adds the match rules and runs handle for every signal until conn
// is closed. Rules that fail are skipped.
func listen(conn *dbus.Conn, rules [][]dbus.MatchOption, handle func(*dbus.Signal)) {
	for _, r := range rules {
		_ = conn.AddMatchSignal(r...)
	}
	ch := make(chan *dbus.Signal, 16)
	conn.Signal(ch)
	go func() {
		for s := range ch { // closed when conn closes
			handle(s)
		}
	}()
}

// sessionPath finds the object path of the caller's login session: the
// session the process belongs to, or else the user's display session (for a
// process started by systemd --user, which is in no session). Signals carry
// the real path, never the "auto" alias.
func sessionPath(conn *dbus.Conn) dbus.ObjectPath {
	manager := conn.Object(login1Dest, login1Path)
	if v, err := conn.Object(login1Dest, login1Path+"/session/auto").GetProperty(login1Session + ".Id"); err == nil {
		if id, ok := v.Value().(string); ok {
			var path dbus.ObjectPath
			if manager.Call(login1Manager+".GetSession", 0, id).Store(&path) == nil {
				return path
			}
		}
	}
	if v, err := conn.Object(login1Dest, login1Path+"/user/self").GetProperty(login1User + ".Display"); err == nil {
		// (so): session id and object path
		if pair, ok := v.Value().([]any); ok && len(pair) == 2 {
			if path, ok := pair[1].(dbus.ObjectPath); ok && path != "/" {
				return path
			}
		}
	}
	return ""
}

func lockKind(locked bool) Kind {
	if locked {
		return SessionLock
	}
	return SessionUnlock
}

// systemSignal translates logind's signals.
func systemSignal(s *dbus.Signal, session dbus.ObjectPath) (Kind, bool) {
	switch {
	case s.Name == login1Manager+".PrepareForSleep" && len(s.Body) == 1:
		start, ok := s.Body[0].(bool)
		if !ok {
			return 0, false
		}
		if start {
			return SystemSleep, true
		}
		return SystemWake, true
	case s.Name == propsIface+"."+propsChanged && session != "" && s.Path == session:
		changed, ok := changedProps(s, login1Session)
		if !ok {
			return 0, false
		}
		if v, ok := changed["LockedHint"]; ok {
			if locked, ok := v.Value().(bool); ok {
				return lockKind(locked), true
			}
		}
	}
	return 0, false
}

// lockedHintInvalidated reports a PropertiesChanged that names LockedHint
// without its new value.
func lockedHintInvalidated(s *dbus.Signal) bool {
	if s.Name != propsIface+"."+propsChanged || len(s.Body) != 3 {
		return false
	}
	if iface, _ := s.Body[0].(string); iface != login1Session {
		return false
	}
	invalidated, _ := s.Body[2].([]string)
	for _, name := range invalidated {
		if name == "LockedHint" {
			return true
		}
	}
	return false
}

// sessionSignal translates the screen saver and Mutter signals.
func sessionSignal(s *dbus.Signal) (Kind, bool) {
	switch s.Name {
	case fdoScreenSaver + ".ActiveChanged", gnomeScreenSave + ".ActiveChanged":
		if len(s.Body) != 1 {
			return 0, false
		}
		active, ok := s.Body[0].(bool)
		if !ok {
			return 0, false
		}
		if active {
			return ScreenSaverStart, true
		}
		return ScreenSaverStop, true
	case propsIface + "." + propsChanged:
		if s.Path != mutterPath {
			return 0, false
		}
		changed, ok := changedProps(s, mutterDisplay)
		if !ok {
			return 0, false
		}
		v, ok := changed["PowerSaveMode"]
		if !ok {
			return 0, false
		}
		// 0 on, 1 standby, 2 suspend, 3 off, -1 unknown
		mode, ok := v.Value().(int32)
		switch {
		case !ok:
		case mode == 0:
			return DisplayWake, true
		case mode > 0:
			return DisplaySleep, true
		}
	}
	return 0, false
}

// changedProps returns the changed properties of a PropertiesChanged signal
// for iface.
func changedProps(s *dbus.Signal, iface string) (map[string]dbus.Variant, bool) {
	if len(s.Body) < 2 {
		return nil, false
	}
	if name, _ := s.Body[0].(string); name != iface {
		return nil, false
	}
	changed, ok := s.Body[1].(map[string]dbus.Variant)
	return changed, ok
}
