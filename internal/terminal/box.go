package terminal

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/files"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What the message box can take beside typed text: a long paste, a picture that
// was dropped, a file of the project after an @, an earlier message, a text that
// was set aside, and what the engine itself offers.

// A paste of more than this is folded into a button.
const (
	pasteRows  = 15
	pasteBytes = 2000
)

const (
	openPaste = "pasted."
	extra     = "extra." // the first rows of the list behind [ + ]
)

// The rows behind [ + ], before the files.
const (
	extraEarlier = iota
	extraAside
	extraEngine
	extraName
	extraPermission
	extraBack // and those after it: the texts set aside
)

// draft is a message that was set aside.
type draft struct {
	text   string
	files  []File
	pasted []string
}

// written is the whole text of the message, with the long pastes behind it.
func (w *window) written() string {
	parts := append([]string{strings.TrimRight(w.draft.String(), " \n")}, w.pasted...)
	parts = slices.DeleteFunc(parts, func(s string) bool { return strings.TrimSpace(s) == "" })
	return strings.Join(parts, "\n\n")
}

func (w *window) emptyBox() {
	w.draft.Set("")
	w.files, w.pasted = nil, nil
}

// paste takes what was pasted into the message box.
func (w *window) paste(text string) {
	if pictures := dropped(text); len(pictures) > 0 {
		for _, p := range pictures {
			w.attach(p, filepath.Base(p))
		}
		return
	}
	if len(text) > pasteBytes || pastedRows(text) > pasteRows {
		w.pasted = append(slices.Clone(w.pasted), strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text))
		return
	}
	w.draft.Insert(text)
}

func pastedRows(text string) int {
	text = strings.TrimRight(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text), "\n")
	return strings.Count(text, "\n") + 1
}

func (w *window) attach(path, name string) {
	if !slices.ContainsFunc(w.files, func(f File) bool { return f.Path == path }) {
		w.files = append(slices.Clone(w.files), File{Path: path, Name: name})
	}
}

// dropped returns the pictures whose paths a terminal pastes when they are
// dropped on it, nothing when the text is anything else.
func dropped(text string) []string {
	text = strings.TrimSpace(text)
	if len(text) > 4000 || strings.ContainsAny(text, "\r\n") {
		return nil
	}
	var all []string
	for _, p := range shellWords(text) {
		p = strings.TrimPrefix(p, "file://")
		switch strings.ToLower(filepath.Ext(p)) {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		default:
			return nil
		}
		if info, err := os.Stat(p); !filepath.IsAbs(p) || err != nil || !info.Mode().IsRegular() {
			return nil
		}
		all = append(all, p)
	}
	return all
}

// shellWords splits a line as a shell would, with quotes and backslashes.
func shellWords(text string) []string {
	var all []string
	var word strings.Builder
	quote, some := rune(0), false
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		switch r := runes[i]; {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '\'' || r == '"'):
			quote, some = r, true
		case r == '\\' && quote != '\'' && i+1 < len(runes):
			i++
			word.WriteRune(runes[i])
			some = true
		case r == ' ' && quote == 0:
			if some {
				all = append(all, word.String())
			}
			word.Reset()
			some = false
		default:
			word.WriteRune(r)
			some = true
		}
	}
	if some {
		all = append(all, word.String())
	}
	return all
}

func pasteName(text string) string { return fmt.Sprintf("Pasted, %d lines", pastedRows(text)) }

// openPasted shows a folded paste, and unfolds or removes it.
func (w *window) openPasted(i int) {
	if i >= len(w.pasted) {
		return
	}
	text := w.pasted[i]
	out := func() {
		if i < len(w.pasted) && w.pasted[i] == text {
			w.pasted = slices.Concat(w.pasted[:i], w.pasted[i+1:])
		}
		w.closePage()
	}
	w.openSheet(&sheet{title: pasteName(text), wide: true, back: w.closePage, rows: func(width int) []row {
		rows := []row{push("Put it into the text", func() { out(); w.draft.Insert(text) }), push("Take it out", out), gap()}
		all := words(text, screen.Normal, 0, width)
		if len(all) > linesMost {
			all = append(all[:linesMost:linesMost], words(fmt.Sprintf("%d more lines are not shown.", len(all)-linesMost), screen.Quiet, 0, width)...)
		}
		return append(rows, all...)
	}})
}

// mention opens the files of the project after an @ that begins a word.
func (w *window) mention() {
	before := w.draft.Before()
	if !strings.HasSuffix(before, "@") || w.project.Folder == "" {
		return
	}
	if head := strings.TrimSuffix(before, "@"); head != "" && !strings.HasSuffix(head, " ") && !strings.HasSuffix(head, "\n") {
		return
	}
	w.projectFiles(false)
}

func (w *window) projectFiles(fromButton bool) {
	folder := w.project.Folder
	p := &page{kind: filesPage, nameFile: fromButton, show: -1, folder: folder, mention: true, waiting: true, keys: true}
	w.page, w.boxed, w.moved = p, false, w.now()
	w.later(func() func() {
		items, err := files.All(w.ctx, folder)
		return func() {
			p.waiting, p.items, w.moved = false, items, w.now()
			if err != nil {
				p.failed = "This folder cannot be read."
			}
			w.mentioned()
		}
	})
}

// mentioned closes the list again when what is typed can be no file of it.
func (w *window) mentioned() {
	p := w.page
	if p == nil || !p.mention || p.nameFile || p.waiting {
		return
	}
	find := p.find.String()
	if strings.Contains(find, " ") || find != "" && len(p.fitting(find)) == 0 {
		w.closePage()
	}
}

// filesMost is how many files are shown at once; more is found by typing.
const filesMost = 200

// fitting returns the places of the items that fit what is looked for. In the
// list of the whole project those whose own name fits come first.
func (p *page) fitting(find string) []int {
	find = strings.ToLower(strings.TrimSpace(find))
	var first, rest []int
	for i, item := range p.items {
		name := strings.ToLower(item.Name)
		switch {
		case !strings.Contains(name, find):
		case !p.mention || strings.Contains(filepath.Base(name), find):
			first = append(first, i)
		default:
			rest = append(rest, i)
		}
	}
	return append(first, rest...)
}

// extras are the rows behind [ + ] that are no files.
func (w *window) extras() []screen.Row {
	var rows []screen.Row
	add := func(i int, label, note string) {
		rows = append(rows, screen.Row{Button: screen.Button{ID: numbered(extra, i), Label: label}, Note: note})
	}
	if w.paired() {
		if w.project.Folder != "" {
			add(extraName, "Name a file", "")
		}
		if mode := w.permission(); mode.Name != "" {
			add(extraPermission, mode.Name, "Permissions")
		}
	}
	if len(w.main.said()) > 0 {
		add(extraEarlier, "An earlier message", "to send it again")
	}
	if w.written() != "" || len(w.files) > 0 {
		add(extraAside, "Set this text aside", "")
	}
	for i, d := range w.aside {
		add(extraBack+i, "Take back: "+oneLine(d.name()), "set aside")
	}
	if e, _, _ := w.chosen(); w.needs.EngineFunctions != nil && e.ID != "" {
		add(extraEngine, "What "+e.Name+" can do", "")
	}
	if len(rows) > 0 {
		rows = append(rows, screen.Row{Words: true})
	}
	return rows
}

func (d draft) name() string {
	switch {
	case strings.TrimSpace(d.text) != "":
		return d.text
	case len(d.pasted) > 0:
		return pasteName(d.pasted[0])
	case len(d.files) > 0:
		return d.files[0].Name
	}
	return ""
}

func (w *window) pressExtra(i int) {
	switch {
	case i == extraEarlier:
		w.openEarlier()
	case i == extraAside:
		w.setAside()
		w.closePage()
	case i == extraName:
		w.projectFiles(true)
	case i == extraPermission:
		w.act(actions.Permissions)
	case i == extraEngine:
		w.openEngineFunctions()
	case i-extraBack < len(w.aside):
		d := w.aside[i-extraBack]
		w.aside = slices.Concat(w.aside[:i-extraBack], w.aside[i-extraBack+1:])
		w.setAside()
		w.draft.Set(d.text)
		w.files, w.pasted = d.files, d.pasted
		w.closePage()
	}
}

// setAside empties the box without losing what is in it.
func (w *window) setAside() {
	if d := (draft{w.draft.String(), w.files, w.pasted}); d.name() != "" {
		w.aside = append(slices.Clone(w.aside), d)
	}
	w.emptyBox()
}

const isAside = "What was in the box is set aside, behind [ + ]."

// leaveBox sets aside what is in the box when the user goes to another conversation: it
// was meant for the one that is left. It reports whether there was anything.
func (w *window) leaveBox() bool {
	if (draft{w.draft.String(), w.files, w.pasted}).name() == "" {
		return false
	}
	w.setAside()
	w.notice = isAside
	return true
}

// leave changes to another conversation. The box is emptied at the click, so that what is
// written while the change is on its way goes along. When it fails, the text comes back.
func (w *window) leave(failed string, work func() (func(), error)) {
	if w.busy {
		return
	}
	left := w.leaveBox()
	w.change(failed, func() (func(), error) {
		done, err := work()
		if err == nil {
			return done, nil
		}
		return func() {
			if n := len(w.aside) - 1; left && n >= 0 {
				d := w.aside[n]
				w.aside = w.aside[:n:n]
				w.draft.Set(d.text + w.draft.String())
				w.files, w.pasted = slices.Concat(d.files, w.files), slices.Concat(d.pasted, w.pasted)
			}
			w.notice = failed
		}, nil
	})
}

// again puts a text into the box; what was there is set aside.
func (w *window) again(text string) {
	if w.written() != "" || len(w.files) > 0 {
		w.notice = isAside
	}
	w.setAside()
	w.draft.Set(text)
	w.closePage()
}

// openEarlier lists what the user has written in this conversation.
func (w *window) openEarlier() {
	all := w.main.said()
	slices.Reverse(all)
	w.openSheet(&sheet{title: "Earlier messages", wide: true, back: func() { w.openFiles(w.project.Folder, false) }, rows: func(int) []row {
		var rows []row
		for _, text := range all {
			if text != "" {
				rows = append(rows, item(oneLine(text), "", func() { w.again(text) }))
			}
		}
		return rows
	}})
}

// openEngineFunctions lists what the engine offers. A click sends it, or puts it
// into the box when something has to be written behind it.
func (w *window) openEngineFunctions() {
	e, _, _ := w.chosen()
	var all []EngineFunction
	read := false
	p := w.openSheet(&sheet{title: "What " + e.Name + " can do", wide: true, back: func() { w.openFiles(w.project.Folder, false) },
		rows: func(width int) []row {
			if read && len(all) == 0 {
				return words(e.Name+" has told nothing yet. It does so when a conversation with it has begun.", screen.Quiet, 0, width)
			}
			var rows []row
			for _, f := range all {
				rows = append(rows, item(f.Name, "", func() {
					if f.More {
						w.again(f.Text + " ")
						if w.paired() {
							w.who = OnlyLead
						}
						return
					}
					w.closePage()
					w.sendMessage(Message{Text: f.Text, To: OnlyLead}) // it is a function of that engine
				}))
				rows = append(rows, words(f.About, screen.Quiet, 2, width)...)
			}
			return rows
		}})
	w.load(p, "What this engine offers could not be read.", func() (func(), error) {
		got, err := w.needs.EngineFunctions(w.ctx, e.ID)
		return func() { all, read = got, err == nil }, err
	})
}
