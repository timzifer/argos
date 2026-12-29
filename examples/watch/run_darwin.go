package main

import (
	"context"
	"runtime"

	"github.com/timzifer/go-macapp/mainthread"
)

// The main run loop must run on the main thread: lock main to it before
// main starts.
func init() { runtime.LockOSThread() }

// run hands the main thread to go-macapp, which runs [NSApp run] there and fn
// on another goroutine. A program with a toolkit that runs the loop itself
// (Fyne, Wails, ...) calls fn directly instead.
func run(ctx context.Context, fn func(context.Context) error) error {
	return mainthread.Run(ctx, fn)
}
