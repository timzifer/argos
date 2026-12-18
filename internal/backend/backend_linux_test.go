//go:build linux

package backend

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func props(path dbus.ObjectPath, iface string, changed map[string]dbus.Variant, invalidated ...string) *dbus.Signal {
	if invalidated == nil {
		invalidated = []string{}
	}
	return &dbus.Signal{
		Path: path,
		Name: propsIface + "." + propsChanged,
		Body: []any{iface, changed, invalidated},
	}
}

func TestSystemSignal(t *testing.T) {
	session := dbus.ObjectPath("/org/freedesktop/login1/session/_32")
	for _, tc := range []struct {
		name string
		sig  *dbus.Signal
		want Kind
		ok   bool
	}{
		{"sleep", &dbus.Signal{Path: login1Path, Name: login1Manager + ".PrepareForSleep", Body: []any{true}}, SystemSleep, true},
		{"wake", &dbus.Signal{Path: login1Path, Name: login1Manager + ".PrepareForSleep", Body: []any{false}}, SystemWake, true},
		{"bad body", &dbus.Signal{Path: login1Path, Name: login1Manager + ".PrepareForSleep", Body: []any{"x"}}, 0, false},
		{"lock", props(session, login1Session, map[string]dbus.Variant{"LockedHint": dbus.MakeVariant(true)}), SessionLock, true},
		{"unlock", props(session, login1Session, map[string]dbus.Variant{"LockedHint": dbus.MakeVariant(false)}), SessionUnlock, true},
		{"other session", props("/org/freedesktop/login1/session/c1", login1Session, map[string]dbus.Variant{"LockedHint": dbus.MakeVariant(true)}), 0, false},
		{"other property", props(session, login1Session, map[string]dbus.Variant{"Active": dbus.MakeVariant(true)}), 0, false},
		{"other interface", props(session, "org.example", map[string]dbus.Variant{"LockedHint": dbus.MakeVariant(true)}), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := systemSignal(tc.sig, session)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("got (%d, %v), want (%d, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
	if !lockedHintInvalidated(props(session, login1Session, map[string]dbus.Variant{}, "LockedHint")) {
		t.Fatal("invalidated LockedHint not recognized")
	}
}

func TestSessionSignal(t *testing.T) {
	mode := func(m int32) *dbus.Signal {
		return props(mutterPath, mutterDisplay, map[string]dbus.Variant{"PowerSaveMode": dbus.MakeVariant(m)})
	}
	for _, tc := range []struct {
		name string
		sig  *dbus.Signal
		want Kind
		ok   bool
	}{
		{"fdo start", &dbus.Signal{Name: fdoScreenSaver + ".ActiveChanged", Body: []any{true}}, ScreenSaverStart, true},
		{"gnome stop", &dbus.Signal{Name: gnomeScreenSave + ".ActiveChanged", Body: []any{false}}, ScreenSaverStop, true},
		{"display on", mode(0), DisplayWake, true},
		{"display off", mode(3), DisplaySleep, true},
		{"display standby", mode(1), DisplaySleep, true},
		{"display unknown", mode(-1), 0, false},
		{"wrong type", props(mutterPath, mutterDisplay, map[string]dbus.Variant{"PowerSaveMode": dbus.MakeVariant("off")}), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := sessionSignal(tc.sig)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("got (%d, %v), want (%d, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestSessionBus runs against a real session bus (CI starts one with
// dbus-run-session) and without a system bus.
func TestSessionBus(t *testing.T) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("no session bus")
	}
	systemBus = func(...dbus.ConnOption) (*dbus.Conn, error) { return nil, errors.New("no system bus in this test") }
	t.Cleanup(func() { systemBus = dbus.ConnectSystemBus })

	ch := make(chan Kind, 8)
	stop, err := Start(func(k Kind) { ch <- k })
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	sender, err := dbus.ConnectSessionBus(dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sender.Close() }()
	if err := sender.Emit("/org/freedesktop/ScreenSaver", fdoScreenSaver+".ActiveChanged", true); err != nil {
		t.Fatal(err)
	}
	select {
	case k := <-ch:
		if k != ScreenSaverStart {
			t.Fatalf("got kind %d, want ScreenSaverStart", k)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ActiveChanged never arrived")
	}

	stop()
	stop()
}

func TestNoBus(t *testing.T) {
	fail := func(...dbus.ConnOption) (*dbus.Conn, error) { return nil, errors.New("down") }
	systemBus, sessionBus = fail, fail
	t.Cleanup(func() { systemBus, sessionBus = dbus.ConnectSystemBus, dbus.ConnectSessionBus })
	if _, err := Start(func(Kind) {}); err == nil {
		t.Fatal("Start without any bus succeeded")
	}
}
