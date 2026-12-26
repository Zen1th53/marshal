package adapters

import (
	"sync"
	"time"
)

const sayEvery = 5 * time.Second

// goesOn says again and again, until stop, how many seconds something has taken.
// What npm prints is not for a screen: adverts, checksums, places of log files.
func goesOn(say func(seconds int)) (stop func()) {
	started, done := time.Now(), make(chan struct{})
	var ticking sync.WaitGroup
	ticking.Go(func() {
		ticker := time.NewTicker(sayEvery)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				say(int(time.Since(started).Seconds()))
			}
		}
	})
	return func() { close(done); ticking.Wait() }
}
