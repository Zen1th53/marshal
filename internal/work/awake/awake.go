package awake

import "sync"

// Keeper keeps the computer awake as long as anybody works. The zero Keeper does nothing.
type Keeper struct {
	// Start keeps the computer awake until stop is called; Mac is the real one. When it
	// cannot, stop is nil.
	Start func() (stop func())

	mu   sync.Mutex
	busy map[string]bool
	stop func()
}

// Works says whether the one with this name works now. Saying it twice does nothing.
func (k *Keeper) Works(name string, now bool) {
	if k.Start == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.busy == nil {
		k.busy = map[string]bool{}
	}
	if now {
		k.busy[name] = true
	} else {
		delete(k.busy, name)
	}
	switch {
	case len(k.busy) > 0 && k.stop == nil:
		k.stop = k.Start()
	case len(k.busy) == 0 && k.stop != nil:
		k.stop()
		k.stop = nil
	}
}
