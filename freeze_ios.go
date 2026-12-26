package main

import (
	"context"
	"time"
)

const (
	pulse  = time.Second
	frozen = 6 * time.Second
)

// watchFreeze tells when the app runs again after the system had it stopped for a while. The app is not
// told: it only sees that the clock of the wall jumped between two beats.
func watchFreeze(ctx context.Context, woke func()) {
	tick := time.NewTicker(pulse)
	defer tick.Stop()
	last := time.Now().Round(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := time.Now().Round(0) // without the clock that may stop with us
		if now.Sub(last) > frozen {
			woke()
		}
		last = time.Now().Round(0)
	}
}
