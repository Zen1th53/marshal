package earlier

import (
	"cmp"
	"slices"
	"strings"
)

// fromAnyone begins the ID of a conversation that only Look finds.
const fromAnyone = "engine"

// Found is a conversation that the user had with an engine itself.
type Found struct {
	Conversation
	Engine string // its name for the user
}

// Sessions tells of a session of an engine whether its text can be read here, or an
// earlier Marshal had it for itself: whatever lies in the engine's histories for this
// folder, listed by Read or Look or not. Of an engine whose histories cannot all be
// looked at, or were partly forbidden, it says so of every session. It is false when
// it is not known which folders Marshal may read.
func (r Reader) Sessions() (here func(engine, session string) bool, ok bool) {
	st := r.state()
	if st.failed != nil {
		return nil, false
	}
	r.anyone = true
	all, there := map[string]bool{}, map[[2]string]bool{}
	for _, e := range engines {
		files, refused, err := r.allowed(e, st)
		if refused || err != nil {
			all[e.name] = true
			continue
		}
		for _, file := range files {
			h, err := e.read(r, file, true)
			if err != nil || !r.heldHere(h.folder) || len(h.turns) == 0 && h.unclear {
				continue // only the engine can read it
			}
			there[[2]string{e.name, h.session}] = true
			there[[2]string{e.name, nameOf(file)}] = true // Claude Code goes on in a new file
		}
	}
	return func(engine, session string) bool { return all[engine] || there[[2]string{engine, session}] }, true
}

// Look lists the conversations that were held in this folder with the engines
// themselves, newest first, whether or not a Marshal was ever used here. It is
// only for a click of the user. known, which may be nil, says which sessions
// the present Marshal has itself; what Read lists is left out too. A folder
// that the user forbade the earlier Marshal to read stays unread.
func (r Reader) Look(known func(engine, session string) bool) ([]Found, []string) {
	st := r.state()
	if st.failed != nil {
		return nil, []string{"The conversations were not looked for, because it is not known which folders Marshal may read here."}
	}
	before := Reader{Folder: r.Folder}
	listed := map[string]bool{}
	r.anyone = true
	var all []Found
	var notes []string
	for _, e := range engines {
		if before.used() {
			there, _ := before.histories(e, st)
			for _, c := range there {
				listed[c.ID] = true
			}
		}
		found, note := r.histories(e, st)
		if note != "" {
			notes = append(notes, strings.Replace(note, "earlier ", "", 1))
		}
		for _, c := range found {
			if listed[c.ID] || known != nil && known(e.name, c.session) {
				continue
			}
			c.ID = fromAnyone + "/" + c.ID
			all = append(all, Found{c.Conversation, e.label})
		}
	}
	slices.SortStableFunc(all, func(x, y Found) int {
		return cmp.Or(y.Time.Compare(x.Time), cmp.Compare(x.ID, y.ID))
	})
	return all, notes
}
