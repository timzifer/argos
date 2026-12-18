package argos

import (
	"fmt"
	"sync"
	"time"

	"github.com/timzifer/argos/internal/backend"
)

// Watcher delivers the events of the kinds it was created for.
type Watcher struct {
	mask   uint16
	events chan Event

	mu     sync.Mutex
	queue  []Event
	wake   chan struct{} // capacity 1: something was queued
	done   chan struct{} // closed by Close
	closed bool
}

// Watch starts watching for kinds, or for every kind this platform supports
// when none is given. Close the Watcher when done.
//
// All Watchers of a process share one connection to the system, opened by
// the first Watch and closed with the last Watcher.
func Watch(kinds ...Kind) (*Watcher, error) {
	var mask uint16
	if len(kinds) == 0 {
		for k := Kind(1); k < kindEnd; k++ {
			if Supported(k) {
				mask |= 1 << k
			}
		}
	}
	for _, k := range kinds {
		if !k.valid() {
			return nil, fmt.Errorf("%w: %d", ErrInvalidKind, uint8(k))
		}
		if !platformSupports(k) {
			return nil, fmt.Errorf("%w: %v", ErrUnsupported, k)
		}
		mask |= 1 << k
	}
	if mask == 0 {
		return nil, ErrUnsupported
	}

	w := &Watcher{
		mask:   mask,
		events: make(chan Event),
		wake:   make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
	if err := hub.add(w); err != nil {
		return nil, err
	}
	go w.deliver()
	return w, nil
}

// Events returns the channel the events arrive on. It is closed after Close.
func (w *Watcher) Events() <-chan Event { return w.events }

// Close stops the Watcher and closes its Events channel; events not yet
// received are dropped. It is safe to call more than once and from any
// goroutine.
func (w *Watcher) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	w.queue = nil
	close(w.done)
	w.mu.Unlock()
	return hub.remove(w)
}

func (w *Watcher) wants(k Kind) bool { return w.mask&(1<<k) != 0 }

// push queues ev without ever blocking: it is called from the system's
// notification thread (the main thread on macOS).
func (w *Watcher) push(ev Event) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.queue = append(w.queue, ev)
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// deliver moves queued events to the Events channel, one at a time.
func (w *Watcher) deliver() {
	defer close(w.events)
	for {
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			return
		}
		var ev Event
		ok := len(w.queue) > 0
		if ok {
			ev = w.queue[0]
			w.queue[0] = Event{}
			w.queue = w.queue[1:]
			if len(w.queue) == 0 {
				w.queue = nil // let the backing array go
			}
		}
		w.mu.Unlock()

		if !ok {
			select {
			case <-w.wake:
				continue
			case <-w.done:
				return
			}
		}
		select {
		case w.events <- ev:
		case <-w.done:
			return
		}
	}
}

// hub owns the platform backend and fans its events out to the Watchers.
var hub = &fanout{start: backend.Start}

type fanout struct {
	start func(emit func(backend.Kind)) (stop func(), err error)

	life sync.Mutex // serializes starting and stopping the backend
	stop func()     // non-nil while the backend runs

	mu       sync.Mutex
	watchers map[*Watcher]struct{}
	last     [(kindEnd - 1) / 2]Kind // last event per pair, 0 if none yet
}

func (h *fanout) add(w *Watcher) error {
	h.life.Lock()
	defer h.life.Unlock()
	if h.stop == nil {
		h.mu.Lock()
		h.last = [len(h.last)]Kind{}
		h.mu.Unlock()
		stop, err := h.start(h.emit)
		if err != nil {
			return fmt.Errorf("argos: %w", err)
		}
		h.stop = stop
	}
	h.mu.Lock()
	if h.watchers == nil {
		h.watchers = map[*Watcher]struct{}{}
	}
	h.watchers[w] = struct{}{}
	h.mu.Unlock()
	return nil
}

func (h *fanout) remove(w *Watcher) error {
	h.life.Lock()
	defer h.life.Unlock()
	h.mu.Lock()
	delete(h.watchers, w)
	empty := len(h.watchers) == 0
	h.mu.Unlock()
	if empty && h.stop != nil {
		h.stop() // without h.mu: the backend may be emitting right now
		h.stop = nil
	}
	return nil
}

// emit is the backend's callback. It may run on any thread, never blocks
// and drops a repeat of the last event of the same pair.
func (h *fanout) emit(bk backend.Kind) {
	k := Kind(bk)
	if !k.valid() {
		return
	}
	ev := Event{Kind: k, Time: time.Now()}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.last[k.pair()] == k {
		return
	}
	h.last[k.pair()] = k
	for w := range h.watchers {
		if w.wants(k) {
			w.push(ev)
		}
	}
}

func platformSupports(k Kind) bool { return backend.Supports(backend.Kind(k)) }
