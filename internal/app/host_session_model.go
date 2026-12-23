package app

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// A provider process starts with the provider's own model, and only then Marshal
// makes the owner's choice again. The model that its first event names is therefore
// not one that answers, and the record leaves it out: nobody changed the model. When
// the choice does not take, the record names the model that answers instead.

// withoutFirstModel takes the model out of the first event of a process.
func (d *hostedDriver) withoutFirstModel(o chattransport.Observation) chattransport.Observation {
	if o.Event == nil || o.Event.Kind != chattransport.EventSession {
		return o
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if o.Generation <= d.named {
		return o // a change while it runs
	}
	d.named = o.Generation
	if d.wanted[chattransport.OptionModel] != "" && o.Event.Model != "" {
		event := *o.Event
		event.Model = ""
		o.Event = &event
	}
	return o
}

// correctModel records the model that answers instead of the chosen one.
func (d *hostedDriver) correctModel(ctx context.Context, generation uint64, chosen, now string) {
	d.mu.Lock()
	told := d.named == generation && d.wanted[chattransport.OptionModel] == chosen
	d.mu.Unlock()
	if !told || now == "" || now == chosen {
		return
	}
	select {
	case d.correct <- chattransport.Observation{Generation: generation, At: time.Now(), Event: &chattransport.Event{Kind: chattransport.EventSession, Model: now}}:
	case <-d.closed:
	case <-ctx.Done():
	}
}
