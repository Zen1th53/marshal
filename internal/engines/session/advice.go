package session

import "slices"

// A session that only advises, as that of the second of two models, must change nothing. It
// is opened in the mode in which its engine does least and stays there. What that mode still
// lets through is taken away where the engine can do that, no request gets a yes, and a
// change that comes all the same ends the answer.

// Advice says whether an engine can be opened with Order.Advises, whether it surely changes
// nothing then, and what the user has to know before. offered are its modes; empty when
// they are not known yet.
func Advice(engine string, offered Modes) (can, sure bool, line string) {
	k := kinds[engine]
	has := slices.ContainsFunc(offered.List, func(c Choice) bool { return c.ID == k.reads })
	switch {
	case k.reads == "" || len(offered.List) > 0 && !has:
		return false, false, k.noAdvice().Text
	case !k.sure:
		return true, false, k.title + " has no mode that surely keeps it from changing files. Marshal opens it in its mode " +
			first(nameIn(offered.List, k.reads), k.reads) + " and says no to whatever it asks for. If it changes a file without asking, Marshal stops it and tells you, but the change is done."
	}
	return true, true, ""
}

func (k kind) noAdvice() *Problem {
	return &Problem{Text: k.title + " has no mode here in which it only reads, so it cannot only advise."}
}

// strays ends the answer of a session that only advises when a call has changed a file
// without asking, or run a command that it has no tool for. Session.mu is held.
func (s *Session) strays(t *turn, o *tool) {
	if !s.order.Advises || t.strayed != "" || o.refused {
		return
	}
	switch {
	case o.kind == "edit", o.kind == "delete", o.kind == "move":
	case s.kind.advice != nil && o.command() != "": // the tool for it was taken away
	default:
		return
	}
	if path := o.path(); path != "" && s.kind.ownFile != nil && s.kind.ownFile(s.order.Env, o.kind, path) != "" {
		return // it keeps notes and plans of its own
	}
	t.strayed = s.kind.title + " should only advise, but it did this without asking: " + s.words(o) + ". Marshal stopped it. What it did is not undone."
	go s.stop(t)
}
