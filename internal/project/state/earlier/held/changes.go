package held

import (
	"context"
	"time"
)

// Changes tells at once whether an earlier Marshal has the folder open, and then each
// time that changes. Only the latest state is kept. The channel closes when ctx ends.
//
// While the folder is free, probe sparingly. A shared lock can briefly prevent
// an earlier Marshal from starting. While it holds the exclusive lock, probes
// cannot take the lock and can check more often for its release.
func Changes(ctx context.Context, folder string, every time.Duration) <-chan bool {
	news := make(chan bool, 1)
	go func() {
		defer close(news)
		is := By(folder)
		news <- is
		interval := func(held bool) time.Duration {
			if held {
				return min(every, 250*time.Millisecond)
			}
			return every
		}
		tick := time.NewTicker(interval(is))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			now := By(folder)
			if now == is {
				continue
			}
			is = now
			tick.Reset(interval(is))
			select {
			case <-news:
			default:
			}
			news <- is // there is room: nobody else sends
		}
	}()
	return news
}
