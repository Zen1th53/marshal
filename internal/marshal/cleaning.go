package marshal

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/project"
)

// What the user forgets goes out of the saved copies too. That can take seconds with many
// copies, so it runs beside everything else, and a notice says how it went.

const cleanedNotes = "cleaned-copies"

// cleaning lets one cleaning run at a time. What is asked for meanwhile is done after it, and
// one notice tells of all.
type cleaning struct {
	mu     sync.Mutex
	runs   bool
	again  bool
	forgot bool      // the user was told that it is done, and so hears how it ended in any case
	since  time.Time // when the first of them began
}

// tookOver names the memory that a proposal became part of. Such a proposal goes without a
// trace, and a copy from while it waited still has its words.
func tookOver(record []byte) string {
	var proposal struct {
		Replaces string `json:"replaces"`
	}
	_ = json.Unmarshal(record, &proposal)
	return proposal.Replaces
}

// cleanCopies runs until life ends; the next start does what was left. forgot says that the
// user has just forgotten something.
func (r *root) cleanCopies(forgot bool) {
	c := &r.cleaning
	c.mu.Lock()
	defer c.mu.Unlock()
	if of, unsure := r.ownCopies(); forgot && (of > 0 || unsure) {
		c.forgot = true
		r.sayOfCopies("Marshal is taking the forgotten memory out of the saved copies of this project.", nil)
	}
	if c.runs {
		c.again = true
		return
	}
	c.runs, c.since = true, time.Now()
	r.beside.Go(func() {
		for {
			did, err := r.opened.CleanCopies(r.life, r.staysForgotten()...)
			if r.life.Err() != nil || !r.cleaned(did, err) {
				return
			}
		}
	})
}

// cleaned tells how a cleaning ended, unless there is another one to do.
func (r *root) cleaned(did project.Cleaned, err error) (again bool) {
	c := &r.cleaning
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.again {
		c.again = false
		return true
	}
	all, _, _ := r.opened.Copies()
	since := 0
	for _, one := range all {
		if !one.TakenAt.Before(c.since) { // Taken is 0 when only names in its journal went
			since++
		}
	}
	did.Copies = max(did.Copies, since) // also what those before it cleaned
	if text, lines := saidOfCleaning(did, err, c.forgot); text != "" {
		r.sayOfCopies(text, lines)
	}
	c.runs, c.forgot = false, false
	return false
}

// sayOfCopies says something new, also when the user has put away what was said before.
func (r *root) sayOfCopies(text string, lines []string) {
	r.before.say(notice{id: cleanedNotes})
	r.before.say(notice{id: cleanedNotes, text: text, lines: lines})
}

// saidOfCleaning is empty when there is nothing to say.
func saidOfCleaning(did project.Cleaned, err error, forgot bool) (text string, lines []string) {
	var said []string
	switch {
	case did.Copies == 1:
		said = append(said, "Forgotten memories were taken out of 1 saved copy.")
	case did.Copies > 1:
		said = append(said, fmt.Sprintf("Forgotten memories were taken out of %d saved copies.", did.Copies))
	case did.Folders > 0:
		said = append(said, "Forgotten memories were taken out of what an earlier restore had left.")
	}
	if err != nil {
		said = append(said, "Not all saved copies could be looked at, so some can still hold forgotten words. The next start of Marshal tries again.")
	}
	holds, copies := false, false
	for _, l := range did.Left {
		if !l.Holds && !forgot { // nobody can tell, and the page of the copies counts those
			continue
		}
		holds, copies = holds || l.Holds, copies || l.Holds && l.ID != ""
		name := "Files of an earlier restore or copy"
		if l.ID != "" {
			name = strings.TrimSpace("The copy " + l.Name)
		} else if l.Name != "" {
			name = "The journal of " + l.Name
		}
		if !l.Made.IsZero() {
			name += " of " + l.Made.Local().Format("2 January 2006, 15:04")
		}
		can := "It can still hold forgotten words."
		if l.Holds {
			can = "It still holds forgotten words."
		}
		lines = append(lines, name+": "+can+" "+l.Why)
	}
	if holds {
		said = append(said, "Marshal could not clean what stands below, and tries again at its next start.")
		if copies {
			said = append(said, "To be rid of the words now, remove the copy under Saved copies.")
		}
	} else if len(lines) > 0 {
		said = append(said, "Marshal could not look into what stands below.")
	}
	if len(said) == 0 && forgot {
		said = append(said, "No saved copy of this project holds the forgotten memory.")
	}
	return strings.Join(said, " "), lines
}

// ownCopies counts the saved copies of this project. unsure says that there can be more.
func (r *root) ownCopies() (of int, unsure bool) {
	all, unreadable, err := r.opened.Copies()
	for _, c := range all {
		if c.Same {
			of++
		}
	}
	return of, err != nil || unreadable > 0
}
