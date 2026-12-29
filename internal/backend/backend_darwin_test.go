//go:build darwin

package backend

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	pobjc "github.com/ebitengine/purego/objc"

	"github.com/timzifer/go-macapp/mainthread"
	objc "github.com/timzifer/go-objc"
)

func init() { runtime.LockOSThread() }

// TestMain drives the main run loop with go-macapp's Run: notifications reach
// their observers through it.
func TestMain(m *testing.M) {
	// Never post the real lock and screen saver names: every application on
	// the Mac would see them.
	suffix := fmt.Sprintf(".%d", os.Getpid())
	for i := range distributedNotes {
		distributedNotes[i].name = "com.github.timzifer.argos.test." + distributedNotes[i].name + suffix
	}
	code := 1
	err := mainthread.Run(context.Background(), func(context.Context) error {
		code = m.Run()
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Run:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func start(t *testing.T) <-chan Kind {
	t.Helper()
	ch := make(chan Kind, 32)
	stop, err := Start(func(k Kind) { ch <- k })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return ch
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

func TestWorkspaceNotifications(t *testing.T) {
	ch := start(t)
	for _, n := range workspaceNotes {
		mainthread.Do(func() {
			ws := pobjc.ID(ClsNSWorkspace).Send(SelSharedWorkspace).Send(SelNotificationCenter)
			ws.Send(SelPostNotificationNameObject, noteNames[n.symbol], pobjc.ID(0))
		})
		expect(t, ch, n.kind)
	}
}

func TestDistributedNotifications(t *testing.T) {
	ch := start(t)
	for _, n := range distributedNotes {
		objc.WithPool(func() {
			dist := pobjc.ID(ClsNSDistributedNotificationCenter).Send(SelDefaultCenter)
			dist.Send(SelPostNotificationNameObjectUserInfoDeliverImmediately,
				objc.NSString(n.name), pobjc.ID(0), pobjc.ID(0), true)
		})
		expect(t, ch, n.kind)
	}
}

func TestStopEndsDelivery(t *testing.T) {
	ch := make(chan Kind, 8)
	stop, err := Start(func(k Kind) { ch <- k })
	if err != nil {
		t.Fatal(err)
	}
	stop()
	stop() // idempotent
	mainthread.Do(func() {
		ws := pobjc.ID(ClsNSWorkspace).Send(SelSharedWorkspace).Send(SelNotificationCenter)
		ws.Send(SelPostNotificationNameObject, noteNames["NSWorkspaceDidWakeNotification"], pobjc.ID(0))
	})
	select {
	case k := <-ch:
		t.Fatalf("got kind %d after stop", k)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestWorkspaceConstants(t *testing.T) {
	if _, err := Start(func(Kind) {}); err != nil {
		t.Fatal(err)
	}
	for _, n := range workspaceNotes {
		if objc.GoString(noteNames[n.symbol]) == "" {
			t.Errorf("%s resolved to an empty name", n.symbol)
		}
	}
}
