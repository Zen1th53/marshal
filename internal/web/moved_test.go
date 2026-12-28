package web_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// movedFolder is a project that was perhaps in another folder before.
type movedFolder struct {
	from   kept[string]
	broken kept[bool]
	said   chan bool
}

func (m *movedFolder) needs() web.Needs {
	needs := newOutside().needs()
	needs.Install = web.InstallNeeds{
		Moved: func() (string, bool) { return m.from.get(), m.from.get() != "" },
		AnswerMoved: func(yes bool) error {
			if m.broken.get() {
				return errors.New("The copy could not be saved.")
			}
			m.said <- yes
			m.from.set("")
			return nil
		},
	}
	return needs
}

const firstPlace = `document.querySelector("#console-first")`

// A project whose folder was perhaps moved asks over the conversation, with two buttons.
func TestMovedFolderIsAsked(t *testing.T) {
	for button, yes := range map[string]bool{"Yes, it is this project": true, "No, it is another project": false} {
		t.Run(button, func(t *testing.T) {
			m := &movedFolder{said: make(chan bool, 2)}
			m.from.set("/Volumes/Old/shop")
			_, p := openWith(t, m.needs())
			p.shows("places.install.moved.folder", "/Volumes/Old/shop")
			b, draw := drawn(t, p)
			b.says(firstPlace+`.textContent`, "Is this the project that was at /Volumes/Old/shop?", "Yes, it is this project", "No, it is another project")

			// What goes wrong is said, and the question stays.
			m.broken.set(true)
			b.run(`press(` + firstPlace + `, "` + button + `")`)
			draw()
			b.says(`document.body.textContent`, "The copy could not be saved.")
			b.says(firstPlace+`.textContent`, "/Volumes/Old/shop")
			m.broken.set(false)
			b.run(`press(` + firstPlace + `, "` + button + `")`)
			if got := <-m.said; got != yes || len(m.said) != 0 {
				t.Errorf("the answer is %v", got)
			}
			p.shows("places.install.moved", nil)
			draw()
			if got := b.says(firstPlace + `.textContent`); strings.Contains(got, "/Volumes/Old/shop") {
				t.Errorf("it still asks: %s", got)
			}
			if then := at(p.json("GET", "/api/board", nil), "places.install.then"); (then != "") != yes {
				t.Errorf("afterwards it says %v", then)
			}
			b.calm()
		})
	}
}

// An answer counts for the folder that was read, no yes goes out while a reply runs, and a
// question that another window has settled goes.
func TestMovedFolderIsSettledOnce(t *testing.T) {
	m := &movedFolder{said: make(chan bool, 2)}
	m.from.set("/w/old")
	_, p := openWith(t, m.needs())
	p.shows("places.install.moved.folder", "/w/old")
	p.says(p.do("install", "moved", fields{"id": "/w/older", "choice": "yes"}), "refused", "settled")
	p.says(p.do("install", "moved", fields{"id": "/w/old", "choice": "perhaps"}), "refused")
	p.tell(fields{"action": "send", "text": "wait"})
	p.shows("console.run", "working")
	p.says(p.do("install", "moved", fields{"id": "/w/old", "choice": "yes"}), "refused", "still runs")
	p.tell(fields{"action": "stop"})
	m.from.set("")
	p.shows("places.install.moved", nil)
	p.says(p.do("install", "moved", fields{"id": "/w/old", "choice": "no"}), "refused", "settled")
	if len(m.said) != 0 {
		t.Error("an old answer was passed on")
	}
}
