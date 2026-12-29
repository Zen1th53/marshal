package terminal

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/files"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What else can be done with the memories: what happened to one, those that are gone, a
// file for another project, and which engine is told of whose work.

func (w *window) moreMemory() bool {
	n := w.needs.Memory
	return n.Gone != nil || n.WriteFile != nil || n.takes() || n.tells()
}

func (n Memory) takes() bool { return n.LookInFile != nil && n.TakeFromFile != nil }
func (n Memory) tells() bool { return n.NotTold != nil && n.Tell != nil }

func (w *window) openMoreMemory() {
	n := w.needs.Memory
	w.openSheet(&sheet{title: "Memory", wide: true, back: w.openMemories, rows: func(width int) []row {
		var rows []row
		if n.Gone != nil {
			rows = append(rows, item("What was forgotten", "", w.openGone))
		}
		if n.WriteFile != nil {
			rows = append(rows, item("Save all memories in a file, for another project", "", w.saveMemories))
		}
		if n.takes() {
			rows = append(rows, item("Take memories from a file", "", w.takeMemories))
		}
		if n.tells() {
			rows = append(rows, item("Which engine is told of whose work", "", w.openTold))
		}
		return rows
	}})
}

// openHistory shows the steps of a memory, the newest first. An earlier text can be
// brought back.
func (w *window) openHistory(m Remembered) {
	n := w.needs.Memory
	var steps []MemoryStep
	read := false
	var p *page
	list := func() {
		w.load(p, "", func() (func(), error) {
			got, err := n.History(m.ID)
			return func() { steps, read = got, err == nil || len(got) > 0 }, err
		})
	}
	bring := func(s MemoryStep) func() {
		return func() {
			if p.waiting {
				return
			}
			w.load(p, "", func() (func(), error) {
				err := n.BringBack(m.ID, s.At)
				return func() {
					if err != nil {
						return
					}
					w.notice = "The earlier text is back."
					if w.page == p {
						w.openMemories() // the page before this one shows the text from before
					}
				}, err
			})
		}
	}
	p = w.openSheet(&sheet{title: "What happened to it", wide: true, back: func() { w.openMemory(m) }, forgot: w.leaveForgotten(m.ID), rows: func(width int) []row {
		rows := words(m.Title, screen.Normal, 0, width)
		if read && len(steps) == 0 {
			return append(append(rows, gap()), words("Nothing is known of its past.", screen.Quiet, 0, width)...)
		}
		for _, s := range slices.Backward(steps) {
			said := strings.TrimSpace(w.clock(s.At) + "  " + stepWord(s.What))
			if s.By != "" {
				said += between + "by " + s.By
			}
			rows = append(append(rows, gap()), words(said, screen.Normal, 0, width)...)
			if s.Before == nil {
				continue
			}
			rows = append(rows, words("Until then it said, as a "+strings.ToLower(kindName(s.Before.Kind))+":", screen.Quiet, 2, width)...)
			rows = append(rows, words(s.Before.Title, screen.Quiet, 4, width)...)
			if s.Before.Body != s.Before.Title {
				rows = append(rows, words(s.Before.Body, screen.Quiet, 4, width)...)
			}
			if n.BringBack != nil {
				r := push("Bring this text back", bring(s))
				r.Indent = 2
				rows = append(rows, r)
			}
		}
		return rows
	}})
	list()
}

func stepWord(what string) string {
	switch what {
	case "replaced":
		return "Took the text of a newer one"
	case "taken over":
		return "Taken over from an earlier Marshal"
	case "from a file":
		return "Taken from a file"
	case "":
		return "Changed"
	}
	return strings.ToUpper(what[:1]) + what[1:]
}

func (w *window) openGone() {
	var all []MemoryGone
	read := false
	p := w.openSheet(&sheet{title: "What was forgotten", wide: true, back: w.openMoreMemory, rows: func(width int) []row {
		if !read {
			return nil
		}
		if len(all) == 0 {
			return words("Nothing was forgotten yet.", screen.Quiet, 0, width)
		}
		rows := words("Forgotten memories are listed without their names, only with their kind, the time and your reason. Saved copies that Marshal has not cleaned can still hold their words. So can the files that the engines keep on this computer, which are not Marshal's to clean. A proposal that you dropped keeps its name.", screen.Quiet, 0, width)
		for _, g := range all {
			name, facts := oneLine(g.Title), []string{kindName(g.Kind), strings.TrimSpace("was only proposed, dropped " + w.clock(g.At))}
			// Earlier records can still have the name of a forgotten memory. Only a proposal
			// is dropped, and without a reason.
			if name == "" || g.Kept || g.Why != "" {
				name, facts = "A "+forgottenKind(g.Kind)+" was forgotten", []string{"", w.clock(g.At)}
				if !g.Kept {
					facts[0] = "was only proposed"
				}
			}
			facts = slices.DeleteFunc(facts, func(s string) bool { return s == "" })
			rows = append(append(rows, gap()), words(name, screen.Normal, 0, width)...)
			rows = append(rows, words(strings.Join(facts, between), screen.Quiet, 2, width)...)
			if g.Why != "" {
				rows = append(rows, words("“"+g.Why+"”", screen.Normal, 2, width)...)
			}
		}
		return rows
	}})
	w.load(p, "", func() (func(), error) {
		got, err := w.needs.Memory.Gone()
		return func() { all, read = got, err == nil || len(got) > 0 }, err
	})
}

// forgottenKind is a kind within a sentence; one that is not known is just a memory.
func forgottenKind(id string) string {
	for _, k := range memoryKinds {
		if k.id == id {
			return strings.ToLower(k.name)
		}
	}
	return "memory"
}

// home is where the files of the user are looked for first.
func (w *window) home() string {
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	return w.project.Folder
}

func (w *window) saveMemories() {
	w.openFilesFor(w.home(), true, &want{title: "Where to", button: "Save the memories in this folder", back: w.openMoreMemory, take: func(folder string) {
		w.savePage("Memories in a file", w.openMoreMemory, func() (string, error) {
			name, content, err := w.needs.Memory.WriteFile()
			if err != nil && len(content) == 0 {
				return "", err
			}
			path, failed := files.Save(folder, name, bytes.NewReader(content))
			if failed != nil {
				return "", errNotWritten
			}
			return path, err // some of them may be missing in it
		})
	}})
}

// savePage writes a file and says where it is.
func (w *window) savePage(name string, back func(), save func() (string, error)) {
	path := ""
	p := w.openSheet(&sheet{title: name, wide: true, back: back, rows: func(width int) []row {
		if path == "" {
			return nil
		}
		rows := words("It is saved in "+path, screen.Fine, 0, width)
		return append(rows, gap(), push("Copy where it is", func() { w.copy("The place of the file", path) }), push("Back", back))
	}})
	w.load(p, "", func() (func(), error) {
		got, err := save()
		return func() { path = got }, err
	})
}

// memoriesMost is how large a file with memories may be.
const memoriesMost = 16 << 20

func (w *window) takeMemories() {
	w.openFilesFor(w.home(), false, &want{title: "Which file", back: w.openMoreMemory, take: w.openMemoryFile})
}

// openMemoryFile shows what is in a file. Only what stays chosen is taken.
func (w *window) openMemoryFile(path string) {
	n := w.needs.Memory
	var content []byte
	var found []MemoryInFile
	chosen := map[string]bool{}
	read := false
	var p *page
	take := func() {
		var ids []string
		for _, m := range found {
			if chosen[m.ID] {
				ids = append(ids, m.ID)
			}
		}
		if len(ids) == 0 || p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			fresh, err := n.TakeFromFile(content, ids)
			return func() {
				if err != nil {
					return
				}
				w.notice = count(fresh, "memory is", "memories are") + " new here."
				if w.page == p {
					w.openMemories()
				}
			}, err
		})
	}
	p = w.openSheet(&sheet{title: "Memories in this file", wide: true, back: w.takeMemories, rows: func(width int) []row {
		if !read {
			return nil
		}
		if len(found) == 0 {
			return words("There is no memory in it.", screen.Quiet, 0, width)
		}
		marked := 0
		for _, on := range chosen {
			if on {
				marked++
			}
		}
		rows := words("What is marked is kept in this project. A click changes it.", screen.Quiet, 0, width)
		if marked == 0 {
			rows = append(rows, push("Keep the marked ones", nil))
		} else {
			rows = append(rows, push("Keep "+count(marked, "memory", "memories"), take))
		}
		rows = append(rows, gap())
		for _, m := range found {
			r := item(oneLine(m.Title), kindName(m.Kind), func() { chosen[m.ID] = !chosen[m.ID] })
			if r.Mark = chosen[m.ID]; m.Known {
				r = item(oneLine(m.Title), "is here already", nil)
			}
			rows = append(append(rows, r), words(m.Body, screen.Quiet, 2, width)...)
		}
		return rows
	}})
	w.load(p, "", func() (func(), error) {
		got, err := files.Read(path, memoriesMost)
		if err != nil {
			return nil, errNotRead
		}
		all, err := n.LookInFile(got)
		return func() {
			if err != nil {
				return
			}
			content, found, read = got, all, true
			for _, m := range all {
				chosen[m.ID] = !m.Known
			}
		}, err
	})
}

// openTold shows for each engine who is told what it did. What nobody is told of stays
// so for each single one.
func (w *window) openTold() {
	n := w.needs.Memory
	var hidden []NotTold
	read := false
	var p *page
	hides := func(reader, author string) bool { return slices.Contains(hidden, NotTold{reader, author}) }
	load := func(change func() error) {
		if p.waiting {
			return
		}
		w.load(p, "", func() (func(), error) {
			if change != nil {
				if err := change(); err != nil {
					return nil, err
				}
			}
			got, err := n.NotTold()
			return func() {
				if err == nil {
					hidden, read = got, true
				}
			}, err
		})
	}
	tell := func(reader, author string, told bool) func() {
		return func() { load(func() error { return n.Tell(reader, author, told) }) }
	}
	p = w.openSheet(&sheet{title: "Which engine is told of whose work", wide: true, back: w.openMoreMemory, rows: func(width int) []row {
		if !read {
			return nil
		}
		rows := words("A new conversation begins with a few lines about what was done in the last ones. A click changes who is told.", screen.Quiet, 0, width)
		for _, author := range w.engines {
			none := hides("", author.ID)
			rows = append(rows, gap(), title("What "+author.Name+" did is told to"))
			all := !none
			for _, reader := range w.engines {
				all = all && !hides(reader.ID, author.ID)
			}
			r := item("Everybody", "", tell("", author.ID, true))
			r.Mark = all
			rows = append(rows, r)
			for _, reader := range w.engines {
				told := !none && !hides(reader.ID, author.ID)
				r := item(reader.Name, "", tell(reader.ID, author.ID, !told))
				if r.Mark = told; none {
					r = item(reader.Name, "", nil)
				}
				rows = append(rows, r)
			}
			r = item("Nobody", "", tell("", author.ID, false))
			r.Mark = none
			rows = append(rows, r)
		}
		return rows
	}})
	load(nil)
}

// count is a number with its word.
func count(n int, one, more string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, more)
}
