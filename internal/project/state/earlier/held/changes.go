package held

import (
	"context"
	"time"
)

// Changes tells at once whether an earlier Marshal has the folder open, and then each
// time when that has changed. It looks that often. One that is not taken gives way to
// the next. The channel is closed when ctx ends.
//
// Each look holds the lock for a moment, and an earlier Marshal that starts in that
// moment takes itself for the second one. So look seldom.
func Changes(ctx context.Context, folder string, every time.Duration) <-chan bool {
	news := make(chan bool, 1)
	go func() {
		defer close(news)
		is := By(folder)
		news <- is
		tick := time.NewTicker(every)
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
			select {
			case <-news:
			default:
			}
			news <- is // there is room: nobody else sends
		}
	}()
	return news
}
