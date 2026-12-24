package marshal

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/web"
)

// root is the running program: the heads, the open project and the Web window.
type root struct {
	*heads
	opened *project.Project
	window *web.Window

	listing sync.RWMutex // read-held while an engine is asked for its models
	closed  bool
}

// open opens the project in folder, connects the branches and serves the Web
// window. state is where everything is kept, or empty for the project branch's
// own place.
func open(h *heads, folder, state string, port int) (*root, error) {
	r := &root{heads: h}
	if state != "" {
		h.project.KeepIn(state)
		// Without state only the project branch knows the place, and it does not
		// tell it yet. The engines branch then says that it has no folder.
		h.engines.Connect(engines.Needs{AdapterFolder: filepath.Join(state, "adapters")})
	}
	var err error
	if r.opened, err = h.project.Open(folder); err != nil {
		return nil, err
	}
	h.conversation.Connect(conversation.Needs{Engine: r.engineOfConversation(), Store: r.storeOfConversation()})
	if r.window, err = h.web.Serve(port, r.needsOfWeb()); err != nil {
		r.close()
		return nil, err
	}
	return r, nil
}

// close stops the windows first, then the turns, then the engines.
func (r *root) close() {
	if r.window != nil {
		r.window.Close()
	}
	r.conversation.Close()
	r.listing.Lock() // the engines branch does not end a list that is being read
	r.closed = true
	r.listing.Unlock()
	r.engines.Stop()
}

// take gives a message of either window to the conversation branch and notes in
// the journal how the turn went.
func (r *root) take(ctx context.Context, m conversation.Message) <-chan conversation.Event {
	if m.Engine == "" {
		m.Engine = r.leading()
	}
	in, out := r.conversation.Take(ctx, m), make(chan conversation.Event)
	go func() {
		defer close(out)
		started := false
		for e := range in {
			if !started {
				started = true
				r.note("A turn with " + m.Engine + " started.")
			}
			switch {
			case e.Kind == conversation.Finished && e.Stopped:
				r.note("The turn was stopped.")
			case e.Kind == conversation.Finished:
				r.note(fmt.Sprintf("The turn finished after %s.", e.Facts.Duration.Round(time.Second)))
			case e.Kind == conversation.Failed:
				r.note("The turn failed: " + e.Text)
			}
			out <- e
		}
	}()
	return out
}

// note writes a line into the journal. A journal that cannot be written does not
// stop a turn.
func (r *root) note(text string) { _ = r.opened.Log(project.Line{Kind: "turn", Text: text}) }

// leading is the engine of a message for which none was chosen: the first one on
// this computer, else the first one there is, whose failure then says why.
func (r *root) leading() string {
	all := r.engines.Engines()
	for _, e := range all {
		if e.Found {
			return e.Name
		}
	}
	if len(all) > 0 {
		return all[0].Name
	}
	return ""
}

// offer is an engine that can be used, with its models.
type offer struct {
	engine engines.Engine
	models engines.Models
}

// offers asks every engine on this computer for its models. One that does not
// answer is left out; the error is the first failure when none answers.
func (r *root) offers(ctx context.Context) ([]offer, error) {
	r.listing.RLock()
	defer r.listing.RUnlock()
	if r.closed {
		return nil, errors.New("Marshal is closing.")
	}
	var found []engines.Engine
	for _, e := range r.engines.Engines() {
		if e.Found {
			found = append(found, e)
		}
	}
	models, failures := make([]engines.Models, len(found)), make([]*engines.Failure, len(found))
	var asked sync.WaitGroup
	for i, e := range found {
		asked.Go(func() { models[i], failures[i] = r.engines.Models(ctx, e.Name) })
	}
	asked.Wait()
	var all []offer
	err := errors.New("No engine that Marshal can use is installed on this computer.")
	for i, e := range found {
		if failures[i] == nil {
			all = append(all, offer{e, models[i]})
		}
	}
	if len(all) > 0 {
		return all, nil
	}
	if len(failures) > 0 {
		err = failed(failures[0])
	}
	return nil, err
}

// convert converts a list one by one.
func convert[A, B any](all []A, one func(A) B) []B {
	var out []B
	for _, a := range all {
		out = append(out, one(a))
	}
	return out
}

// relay converts a stream event by event. Its reader reads to the end.
func relay[A, B any](in <-chan A, one func(A) B) <-chan B {
	out := make(chan B)
	go func() {
		defer close(out)
		for a := range in {
			out <- one(a)
		}
	}()
	return out
}
