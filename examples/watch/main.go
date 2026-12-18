// Command watch prints every event argos reports until Ctrl-C.
//
//	CGO_ENABLED=0 go run ./examples/watch
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/timzifer/argos"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	// run drives the main run loop on macOS (see run_darwin.go) and just
	// calls the function elsewhere.
	if err := run(ctx, watch); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func watch(ctx context.Context) error {
	w, err := argos.Watch()
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()
	fmt.Println("watching; lock the screen, let it sleep, start the screen saver ...")
	for {
		select {
		case ev := <-w.Events():
			fmt.Println(ev)
		case <-ctx.Done():
			return nil
		}
	}
}
