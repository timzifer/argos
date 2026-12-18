package argos

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/timzifer/argos/internal/backend"
)

// fake replaces the platform backend for the duration of a test.
type fake struct {
	mu      sync.Mutex
	emit    func(backend.Kind)
	starts  int
	stops   int
	failing bool
}

func useFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{}
	old := hub.start
	hub.start = func(emit func(backend.Kind)) (func(), error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.failing {
			return nil, errors.New("backend down")
		}
		f.starts++
		f.emit = emit
		return func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.stops++
			f.emit = nil
		}, nil
	}
	t.Cleanup(func() { hub.start = old })
	return f
}

func (f *fake) send(ks ...Kind) {
	f.mu.Lock()
	emit := f.emit
	f.mu.Unlock()
	for _, k := range ks {
		if emit != nil {
			emit(backend.Kind(k))
		}
	}
}

func (f *fake) counts() (starts, stops int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts, f.stops
}

func next(t *testing.T, w *Watcher) Kind {
	t.Helper()
	select {
	case ev, ok := <-w.Events():
		if !ok {
			t.Fatal("Events closed")
		}
		if ev.Time.IsZero() {
			t.Fatal("event without time")
		}
		return ev.Kind
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
	}
	return 0
}

func nothing(t *testing.T, w *Watcher) {
	t.Helper()
	select {
	case ev := <-w.Events():
		t.Fatalf("unexpected %v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

func mustWatch(t *testing.T, kinds ...Kind) *Watcher {
	t.Helper()
	w, err := Watch(kinds...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func TestKindsMatchBackend(t *testing.T) {
	pairs := map[Kind]backend.Kind{
		SystemSleep: backend.SystemSleep, SystemWake: backend.SystemWake,
		DisplaySleep: backend.DisplaySleep, DisplayWake: backend.DisplayWake,
		SessionLock: backend.SessionLock, SessionUnlock: backend.SessionUnlock,
		ScreenSaverStart: backend.ScreenSaverStart, ScreenSaverStop: backend.ScreenSaverStop,
	}
	if len(pairs) != len(Kinds()) {
		t.Fatalf("%d kinds, %d mapped", len(Kinds()), len(pairs))
	}
	for k, b := range pairs {
		if uint8(k) != uint8(b) {
			t.Errorf("%v = %d, backend has %d", k, k, b)
		}
	}
}

func TestKindString(t *testing.T) {
	if s := SessionUnlock.String(); s != "SessionUnlock" {
		t.Fatal(s)
	}
	if s := Kind(0).String(); s != "Kind(0)" {
		t.Fatal(s)
	}
	if SystemSleep.pair() != SystemWake.pair() || SystemWake.pair() == DisplaySleep.pair() {
		t.Fatal("pairs are off")
	}
}

func TestDeliveryAndFilter(t *testing.T) {
	f := useFake(t)
	all := mustWatch(t)
	locks := mustWatch(t, SessionLock, SessionUnlock)

	f.send(SystemSleep, SessionLock, SystemWake, SessionUnlock)
	for _, want := range []Kind{SystemSleep, SessionLock, SystemWake, SessionUnlock} {
		if got := next(t, all); got != want {
			t.Fatalf("all: got %v, want %v", got, want)
		}
	}
	for _, want := range []Kind{SessionLock, SessionUnlock} {
		if got := next(t, locks); got != want {
			t.Fatalf("locks: got %v, want %v", got, want)
		}
	}
	nothing(t, locks)
}

func TestRepeatsAreDropped(t *testing.T) {
	f := useFake(t)
	w := mustWatch(t)
	f.send(SessionLock, SessionLock, ScreenSaverStart, SessionLock, SessionUnlock, SessionUnlock, ScreenSaverStart)
	for _, want := range []Kind{SessionLock, ScreenSaverStart, SessionUnlock} {
		if got := next(t, w); got != want {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	nothing(t, w)
}

func TestSlowReaderLosesNothing(t *testing.T) {
	f := useFake(t)
	w := mustWatch(t, SystemSleep, SystemWake)
	const n = 1000
	for i := 0; i < n; i++ { // never blocks, nobody reads yet
		f.send(SystemSleep, SystemWake)
	}
	for i := 0; i < 2*n; i++ {
		want := SystemSleep
		if i%2 == 1 {
			want = SystemWake
		}
		if got := next(t, w); got != want {
			t.Fatalf("event %d: got %v, want %v", i, got, want)
		}
	}
}

func TestBackendLifecycle(t *testing.T) {
	f := useFake(t)
	a, err := Watch()
	if err != nil {
		t.Fatal(err)
	}
	b, err := Watch()
	if err != nil {
		t.Fatal(err)
	}
	if starts, _ := f.counts(); starts != 1 {
		t.Fatalf("%d starts for two watchers", starts)
	}
	_ = a.Close()
	if _, stops := f.counts(); stops != 0 {
		t.Fatal("stopped while a watcher is left")
	}
	_ = b.Close()
	_ = b.Close()
	if _, ok := <-b.Events(); ok {
		t.Fatal("Events open after Close")
	}
	if starts, stops := f.counts(); starts != 1 || stops != 1 {
		t.Fatalf("starts %d, stops %d", starts, stops)
	}

	// A new backend starts without memory of the old one's last events.
	c := mustWatch(t)
	f.send(SessionLock)
	if next(t, c) != SessionLock {
		t.Fatal("wrong first event")
	}
	_ = c.Close()
	c2 := mustWatch(t)
	f.send(SessionLock)
	if next(t, c2) != SessionLock {
		t.Fatal("repeat across restarts dropped")
	}
}

func TestCloseWhileUnread(t *testing.T) {
	f := useFake(t)
	w := mustWatch(t)
	f.send(SystemSleep, SystemWake)
	_ = w.Close()
	for range w.Events() { // drains and ends
	}
}

func TestWatchErrors(t *testing.T) {
	f := useFake(t)
	if _, err := Watch(Kind(0)); !errors.Is(err, ErrInvalidKind) {
		t.Fatalf("Kind(0): %v", err)
	}
	if _, err := Watch(kindEnd); !errors.Is(err, ErrInvalidKind) {
		t.Fatalf("kindEnd: %v", err)
	}
	f.failing = true
	if Supported(SystemSleep) {
		if _, err := Watch(); err == nil {
			t.Fatal("Watch with a failing backend succeeded")
		}
	} else if _, err := Watch(SystemSleep); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unsupported platform: %v", err)
	}
}

func TestConcurrentUse(t *testing.T) {
	f := useFake(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				w, err := Watch()
				if err != nil {
					t.Error(err)
					return
				}
				f.send(SystemSleep, SystemWake)
				_ = w.Close()
			}
		}()
	}
	wg.Wait()
	if starts, stops := f.counts(); starts != stops {
		t.Fatalf("starts %d, stops %d", starts, stops)
	}
}
