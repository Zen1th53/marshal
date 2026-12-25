package session

import "slices"

// A session that only advises, as that of the second of two models, must change nothing. So
// only an engine takes part that something other than its model's own word holds: tools that
// were taken away, a sandbox, or a request before each change, which gets no yes here. It is
// opened in its reading mode and stays there. A change that comes all the same ends the
// answer; that is the last net, because the change is done then.

// Advice says whether an engine can be opened with Order.Advises, and if not, why. offered
// are its modes; empty when they are not known yet.
func Advice(engine string, offered Modes) (can bool, line string) {
	k := kinds[engine]
	if k.reads == "" || len(offered.List) > 0 && !slices.ContainsFunc(offered.List, func(c Choice) bool { return c.ID == k.reads }) {
		return false, k.noAdvice().Text
	}
	return true, ""
}

func (k kind) noAdvice() *Problem {
	if k.loose != "" {
		return &Problem{Text: k.title + " cannot be the second model: " + k.loose}
	}
	return &Problem{Text: k.title + " has no mode here in which it only reads, so it cannot only advise."}
}

// onlyReads is why such a change was not done. The engine's own words can name its tools.
const onlyReads = "In this mode it only reads."

// denied reports that a change which the engine never asked about failed in the mode in
// which it only reads: it did not go wrong, but the mode refused it. Session.mu is held.
func (s *Session) denied(o *tool) bool {
	changes := o.kind == "edit" || o.kind == "delete" || o.kind == "move"
	if s.order.Advises && s.kind.noShell && o.command() != "" { // the tool for it was taken away
		changes = true
	}
	return changes && !o.asked && s.kind.reads != "" && s.optionLocked(Mode).current == s.kind.reads
}

// strays ends the answer of a session that only advises when a call has changed a file
// without asking, or run a command that it has no tool for. Session.mu is held.
func (s *Session) strays(t *turn, o *tool) {
	if !s.order.Advises || t.strayed != "" || o.refused {
		return
	}
	switch {
	case o.kind == "edit", o.kind == "delete", o.kind == "move":
	case s.kind.noShell && o.command() != "": // the tool for it was taken away
	default:
		return
	}
	if path := o.path(); path != "" && s.kind.ownFile != nil && s.kind.ownFile(s.order.Env, o.kind, path) != "" {
		return // it keeps notes and plans of its own
	}
	t.strayed = s.kind.title + " should only advise, but it did this without asking: " + s.words(o) + ". Marshal stopped it. What it did is not undone."
	go s.stop(t)
}
