package terminal

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
	"github.com/Zen1th53/marshal/internal/terminal/answers"
	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/files"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What a click on a numbered thing means; the number is its place in its list.
const (
	openConversation = "conversation."
	chooseModel      = "model." // engine.model
	chooseEffort     = "effort."
	choosePermission = "permission."
	pickFile         = "file."
	removeFile       = "attached."
	answer           = "answer." // card.choice
	pressButton      = "press."  // the entry of a failure
	signInHere       = "signin." // in the same way
	pressCard        = "card."   // of the card under the conversation
	pressRow         = "row."    // of a sheet
	openJob          = "job."
	pressJob         = "work."   // a button under a job
	showWhole        = "whole."  // all rows of a long question
	elsewhereID      = "other.0" // the conversation that wants a look
	answerWords      = "why."    // as for answer, with words of the user
)

func numbered(what string, i int) string { return what + strconv.Itoa(i) }

type pageKind int

const (
	menuPage pageKind = iota
	conversationsPage
	enginesPage
	permissionsPage
	filesPage
	sheetPage
)

// page is the list that is open over the conversation.
type page struct {
	kind      pageKind
	find      editor.Text
	selected  int          // the row the keys stand on
	keys      bool         // a key has moved it, so it is shown
	first     int          // the row at the top
	show      int          // a row to bring into view, or -1
	shown     []screen.Row // as last painted
	waiting   bool
	loads     int  // how often a sheet was loaded
	rereading bool // it is being read again quietly
	failed    string
	cancel    context.CancelFunc // of the search under way

	conversations []Conversation
	folder        string
	items         []files.Item
	choosing      bool  // a folder is looked for, not a file
	want          *want // what the file or the folder is for; nil: as described at openFiles
	mention       bool  // shows the whole project
	nameFile      bool  // opened by button, without an @ in the draft

	ofSecond bool // of the models: a click chooses the second one

	sheet *sheet
	do    []func() // of the shown rows of a sheet
	side  []func() // of their second buttons
}

// back goes to the page before this one.
func (w *window) back() {
	if p := w.page; p != nil && p.sheet != nil && p.sheet.back != nil {
		p.sheet.back()
		return
	} else if p != nil && p.want != nil {
		p.want.back()
		return
	}
	w.openMenu()
}

func (w *window) toggleMenu() {
	w.toggled = w.now()
	if w.page != nil {
		w.closePage()
		return
	}
	w.openMenu()
}

func (w *window) openMenu() {
	w.page, w.boxed, w.moved = &page{kind: menuPage, show: -1}, false, w.now()
	w.refresh()
	w.askResults()
}

func (w *window) openConversations() {
	w.page, w.boxed, w.moved = &page{kind: conversationsPage, show: -1}, false, w.now()
	w.search()
}

// search lists the conversations that fit Find; the newest search counts.
func (w *window) search() {
	p := w.page
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithCancel(w.ctx)
	p.cancel, p.waiting, p.failed = cancel, true, ""
	find := strings.TrimSpace(p.find.String())
	w.later(func() func() {
		list, err := w.needs.Conversations(ctx, find)
		list = pinnedFirst(list)
		return func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			if !slices.Equal(list, p.conversations) {
				w.moved = w.now()
			}
			p.waiting, p.conversations, p.selected = false, list, 0
			if err != nil {
				p.failed = "The conversations could not be listed."
			}
		}
	})
}

func (w *window) openEngines() {
	w.page, w.boxed, w.moved = &page{kind: enginesPage}, false, w.now()
	w.page.show = w.page.marked(w)
	w.loadEngines()
	w.askStates()
}

// loadEngines asks for the engines, also at the start, because the last line names the
// present one, and when a setting was changed, because new work begins with what the
// settings say.
func (w *window) loadEngines() {
	p := w.page
	if p != nil && !p.ofEngines() {
		p = nil // it is about something else
	}
	if p != nil {
		p.waiting = true
	}
	w.lists++
	if w.listing++; w.listing == 1 {
		w.listingFrom = w.now()
	}
	w.askEngines(w.lists, p, 0)
}

// ofEngines reports whether the page shows what the list of engines says.
func (p *page) ofEngines() bool { return p.kind == enginesPage || p.kind == permissionsPage }

// askStates asks how the engines stand, for those that cannot be chosen.
func (w *window) askStates() {
	if w.needs.EngineStates == nil {
		return
	}
	w.stating++
	w.later(func() func() {
		states, err := w.needs.EngineStates(w.ctx)
		return func() {
			w.stating--
			if err == nil || len(states) > 0 { // what is known counts also with an error
				w.states = states
				if w.page != nil && w.page.kind == enginesPage {
					w.moved = w.now()
				}
			}
		}
	})
}

// missingRows are the engines that cannot be chosen now, dimmed, each with how it
// stands. They come last, so that they push nothing away.
func (w *window) missingRows() []screen.Row {
	var rows []screen.Row
	width := screen.PageText(w.cols, false, w.placed())
	for _, s := range w.states {
		if slices.ContainsFunc(w.engines, func(e Engine) bool { return e.ID == s.ID || strings.EqualFold(e.Name, s.Name) }) {
			continue
		}
		if rows == nil {
			rows = []screen.Row{{Words: true}, {Button: screen.Button{Label: "Not ready to use"}, Head: true}}
		}
		sentence := s.Sentence
		if s.Usable || sentence == "" { // its own sentence would say that all is well
			sentence = "Its models could not be read."
			if w.listing > 0 {
				sentence = cmp.Or(w.setup, "Its models are still being asked for.")
			}
		}
		rows = append(rows, screen.Row{Button: screen.Button{Label: s.Name}, Off: true})
		for _, r := range words(sentence, screen.Quiet, 2, width) {
			rows = append(rows, r.Row)
		}
	}
	if rows != nil { // the buttons that help are there
		rows = append(rows, screen.Row{Button: screen.Button{ID: actions.States, Label: actions.Get(actions.States).Label}, Push: true})
	}
	return rows
}

// openFiles lists a folder, to choose a file in it that goes with the message, or the
// folder itself to work in.
func (w *window) openFiles(folder string, choosing bool) { w.openFilesFor(folder, choosing, nil) }

// want is another reason to choose a file or a folder.
type want struct {
	title, button string // button chooses the folder that is shown
	take          func(path string)
	back          func()
}

func (w *window) openFilesFor(folder string, choosing bool, purpose *want) {
	p := &page{kind: filesPage, show: -1, folder: folder, choosing: choosing, want: purpose, waiting: true}
	w.page, w.boxed, w.moved = p, false, w.now()
	w.later(func() func() {
		items, err := files.List(folder)
		return func() {
			if choosing {
				items = slices.DeleteFunc(items, func(i files.Item) bool { return !i.Folder })
			}
			p.waiting, p.items, w.moved = false, items, w.now()
			if err != nil {
				p.failed = "This folder cannot be read."
			}
		}
	})
}

func (w *window) newConversation() {
	change := w.leave
	if w.main.conversation == "" && len(w.main.entries) == 0 {
		change = w.change // it is a new one already, and what is written is for it
	}
	change("", func() (func(), error) { // it cannot fail
		return func() {
			w.show("", nil)
			w.askLast()
			w.askCuts()
			w.beginNew()
		}, nil
	})
}

// beginNew asks for what a new conversation begins with, which may have changed. What
// another window has chosen for it comes with the answer. The second model is asked for by
// itself as well, and nothing is sent before it is known: the list can take long.
func (w *window) beginNew() {
	w.loadEngines()
	w.freshList, w.freshPairs = w.lists, w.pairs
	if !w.asksNext() || len(w.engines) == 0 { // without a list it could not be named
		return
	}
	w.change("", func() (func(), error) { // it cannot fail
		second := w.needs.Two.Next(w.ctx)
		return func() {
			if w.untouched() {
				w.takeNext(second)
			}
		}, nil
	})
}

// change runs something that decides where the next message goes; until it is
// done nothing is sent.
func (w *window) change(failed string, work func() (func(), error)) {
	if w.busy {
		return
	}
	w.busy = true
	w.later(func() func() {
		done, err := work()
		return func() {
			w.busy = false
			if err != nil {
				w.notice = failed
			} else {
				done()
			}
			w.hearAgain()
			w.catchUp()
		}
	})
}

// open opens an earlier conversation. When its reply is still coming, that is
// followed from its beginning.
func (w *window) open(id string) {
	change := w.leave
	if id == w.main.conversation {
		change = w.change
	}
	w.openWith(change, id, w.needs.Follow)
}

// openAgain reads the conversation on the screen again. No reply is coming there.
func (w *window) openAgain(id string) { w.openWith(w.change, id, nil) }

func (w *window) openWith(change func(string, func() (func(), error)), id string, follow follower) {
	if !w.busy { // else nothing is opened now
		w.opening = id
	}
	change("This conversation could not be opened.", func() (func(), error) {
		s, err := w.stands(id, follow, false)
		return func() {
			w.show(id, s.past)
			w.goOn(s)
		}, err
	})
}

// show puts an earlier conversation on the screen, or a new one, whose id is "".
func (w *window) show(conversation string, past []Past) {
	w.full = ""
	w.lend(past)
	w.allowed = allowed{}
	w.permissionFrom(past)
	w.second, w.who, w.discuss, w.modes, w.heard = w.secondOf(past), Both, false, nil, nil
	w.untold = false
	w.put(conversation, past)
	w.look(w.main)
	w.queued, w.tokens = nil, Facts{}
	w.askQueue()
}

// put makes the rows of the conversation anew.
func (w *window) put(conversation string, past []Past) {
	if t := w.main.turn; t != nil { // only one that was followed can be left
		t.left = true
		t.cancel()
	}
	k := w.main
	*k = talk{conversation: conversation}
	w.moved, w.offers, w.silent = w.now(), nil, nil
	past = leadFirst(past)
	var after []string
	finish := func() {
		for _, line := range after {
			w.add(k, screen.Entry{Kind: screen.Facts, Text: line})
		}
		after = nil
	}
	silent := 0 // how many replies of the last turn have failed
	for i, m := range past {
		if m.FromUser {
			finish()
		}
		after = append(after, m.After...)
		at := w.clock(m.At)
		if m.FromUser {
			k.name(w.addYou(k, m.Text, m.Files, at), m.Turn)
			if m.Withheld {
				w.add(k, screen.Entry{Kind: screen.Facts, Text: "This part is no longer told to engines."})
			}
			continue
		}
		// The same steps as for a reply that is coming, at another time.
		t := &turn{began: true}
		k.turn = t
		later := slices.ContainsFunc(past[i+1:], func(p Past) bool { return p.FromUser })
		named := m.By.EngineID != "" || m.BySecond
		if named {
			h := w.answeredBy(*w.headOf(m.By, m.BySecond), cmp.Or(m.Answered, m.Facts.Model))
			t.by = &h
			w.addHead(k, *t.by, at)
			if m.Failure == "" && !m.CutOff && !m.EndedByMarshal {
				m.Facts = t.by.facts(m.Facts)
			}
		}
		first := len(k.entries)
		for _, p := range m.Pieces {
			switch {
			case p.Exchange != nil:
				w.exchange(k, t, *p.Exchange)
			case p.Note != "":
				w.add(k, screen.Entry{Kind: screen.Facts, Text: p.Note})
			case p.Activity != nil:
				w.step(k, t, "", *p.Activity)
			case p.Question != nil:
				w.askedBefore(k, t, *p.Question, first)
			case p.Added != nil:
				w.addDuringReply(k, p.Added.Text, p.Added.Files, "")
			case p.Thought != "":
				t.thought = p.Thought
				w.keepThought(k, t)
			case strings.TrimSpace(p.Text) != "":
				t.no = false
				w.add(k, screen.Entry{Kind: screen.Reply, Text: p.Text})
			}
		}
		w.closeExchange(k, t)
		t.todo = m.Steps
		w.keepToDo(k, t)
		m.Stopped = m.Stopped && !m.CutOff && !m.EndedByMarshal
		w.sayFacts(k, m.Facts, m.Stopped)
		if m.BySecond && !later && m.Facts != (Facts{}) {
			w.offerAdvice(w.lastKey, m.Failure == "" && !m.CutOff && !m.EndedByMarshal)
		}
		if m.Failure != "" && t.no {
			if !k.saidInCard(m.Failure) {
				w.add(k, screen.Entry{Kind: screen.Reply, Text: m.Failure})
			}
		} else if m.Failure != "" {
			at := m.SignIn
			if later { // it is an old story
				at = nil
			}
			w.fail(k, m.Failure, m.Button, at)
			t.held, t.excused = m.Held, m.Limited || m.SignIn != nil
			if !later {
				w.fellSilent(k, t, w.silenceBefore(t, past))
				if silent++; silent == 2 {
					w.dropOffers() // neither of the two has answered
				}
			}
		}
		for _, n := range m.Notes {
			w.add(k, screen.Entry{Kind: screen.Facts, Text: n})
		}
		if m.Stopped && !slices.ContainsFunc(k.entries[first:], stoppedFacts) {
			w.add(k, screen.Entry{Kind: screen.Facts, Text: stoppedWord})
		}
		if m.CutOff {
			// Both replies of a turn can be cut off, and it is sent again as one.
			w.sayCutOff(k, m.Turn, !later && !slices.ContainsFunc(past[i+1:], func(p Past) bool { return p.CutOff }))
		} else if m.EndedByMarshal {
			w.sayEndedByMarshal(k)
		}
		if first < len(k.entries) && !named { // only the first piece carries the time
			k.entries[first].At = at
		}
		if m.BySecond {
			k.markColumns(first - 1)
		}
		k.turn, k.trouble = nil, false
	}
	finish()
}

// lend shows and uses the engine an opened conversation was held with, until the
// user chooses another one or leaves the conversation: then the choice from
// before counts again.
func (w *window) lend(past []Past) {
	if w.before != nil {
		w.choice, w.picks, w.before = w.before.choice, w.before.picks, nil
	}
	for i := len(past) - 1; i >= 0; i-- {
		if c := past[i].Choice; past[i].FromUser && c.EngineID != "" {
			w.before = &picked{w.choice, w.picks}
			w.choice, w.picks = c, 1
			return
		}
	}
}

type picked struct {
	choice Choice
	picks  int
}

// askedBefore shows a question of an earlier reply, with its answer. The step
// before it that a no has ended is not shown as failed.
func (w *window) askedBefore(k *talk, t *turn, q PastQuestion, first int) {
	answer := strings.TrimSpace(q.Answer)
	t.no = q.No || saysNo([]QuestionChoice{{Label: answer}}, 0)
	text, plan := askWords(q.Text, q.Plan)
	card := w.add(k, screen.Entry{Kind: screen.Question, Text: text, Plan: plan, Changes: showsChange(text), More: reasonWords(q.Reason), Answer: withTheWords(cmp.Or(answer, "Not answered"), q.Words), No: t.no || answer == ""})
	card.All.ID = numbered(showWhole, card.Key)
	if !t.no {
		return
	}
	for i := len(k.entries) - 2; i >= first && k.entries[i].Kind != screen.Question; i-- {
		if e := &k.entries[i]; e.Kind == screen.Step && e.State == screen.Failed {
			e.State = screen.Refused
			return
		}
	}
}

// actOn carries out a click on a numbered thing.
func (w *window) actOn(id string) {
	what, rest, _ := strings.Cut(id, ".")
	first, second, _ := strings.Cut(rest, ".")
	i, err := strconv.Atoi(first)
	if err != nil {
		return
	}
	j, _ := strconv.Atoi(second)
	switch what + "." {
	case "startOptions.":
		w.startOptions(i)
	case answer:
		w.clickAnswer(i, j)
	case answerWords:
		w.openWhy(i, j)
	case copyReply:
		if _, all := w.at.reply(i); all != nil {
			w.copy("The reply", replyText(all))
		}
	case sendAgain, leaveIt:
		w.decideCutOff(i, what+"." == sendAgain)
	case replyDetails:
		w.openDetails(w.at, i)
	case letGo:
		w.letGo()
	case pressQueue:
		w.pressQueued(i, j)
	case openPaste:
		w.openPasted(i)
	case extra:
		w.pressExtra(i)
	case talksElsewhere:
		w.openTalks()
	case aboutConversation:
		if w.page != nil && i < len(w.page.conversations) {
			w.openAbout(w.page.conversations[i])
		}
	case pressSide:
		if w.page != nil && i < len(w.page.side) && w.page.side[i] != nil {
			w.page.side[i]()
		}
	case removeFile:
		if i < len(w.files) {
			w.files = slices.Concat(w.files[:i], w.files[i+1:])
		}
	case openConversation:
		if w.page == nil || i >= len(w.page.conversations) {
			return
		}
		id := w.page.conversations[i].ID
		w.page = nil
		w.open(id)
	case pressButton:
		if b, ok := w.at.holds(i).buttons[i]; ok {
			w.press(b)
		}
	case signInHere:
		w.signInHere(i)
	case treeButton:
		if v := w.tree; v != nil && i >= 0 && i < len(v.buttons) {
			w.moved = w.now()
			v.buttons[i]()
		}
	case pressCard:
		w.pressOnCard(i)
	case pressRow:
		if w.page != nil && i < len(w.page.do) && w.page.do[i] != nil {
			w.page.do[i]()
		}
	case openJob:
		if i < len(w.jobs) {
			w.page = nil
			w.look(w.jobs[i])
		}
	case pressJob:
		w.pressOnJob(i)
	case showWhole:
		if e := w.holder(i).entry(i); e != nil {
			e.Whole = !e.Whole
			e.Rev++
			w.moved = w.now()
		}
	case "other.":
		w.openElsewhere()
	case pickFile:
		w.pick(i)
	case chooseModel:
		if i >= len(w.engines) || j >= len(w.engines[i].Models) {
			return
		}
		if w.page != nil && w.page.ofSecond {
			w.chooseSecond(i, j)
			return
		}
		m := w.engines[i].Models[j]
		c := Choice{EngineID: w.engines[i].ID, ModelID: m.ID}
		if effort := w.chosenEffort(); m.effort(effort).ID != "" || c.EngineID == w.choice.EngineID && c.ModelID == w.choice.ModelID {
			c.Effort = effort
		}
		w.choose(c)
	case chooseEffort:
		if w.page != nil && w.page.ofSecond {
			w.effortOfSecond(i)
			return
		}
		if _, m, _ := w.chosen(); i < len(m.Levels) {
			c := w.present() // the effort belongs to the model on the screen
			c.Effort = m.Levels[i].ID
			w.choose(c)
		}
	case choosePermission:
		w.choosePermission(i)
	case whoAnswers:
		if i < len(answers.All) && w.paired() {
			w.who, w.discuss, w.choosing = answers.All[i].Who, answers.All[i].Discuss, false
		}
	case stopOne:
		w.stopOne(i == 1)
	case letLeadAct:
		w.letLeadAct(i)
	case goOnAlone:
		w.goOnAlone(j == 1)
	case pairButton:
		w.pressPair(i)
	}
}

// choose leaves the page open: after the model comes the effort.
func (w *window) choose(c Choice) {
	if !w.busy {
		w.picks++
		w.before, w.unsent = nil, true
	}
	w.change("", func() (func(), error) { // it cannot fail
		return func() {
			engine := w.present().EngineID
			w.choice, w.held = c, Choice{}
			if w.needs.Two.Choose != nil {
				w.pairs++
				defer w.tellPair() // with the mode that is decided here
			}
			if c.EngineID != engine {
				// Its modes are others, also when they are called the same. The one that
				// is shown now is sent too: the conversation may know this engine in
				// another mode. A new conversation begins in it anyway.
				w.allowed = allowed{}
				if w.main.conversation != "" {
					w.allowed = allowed{engine: c.EngineID, id: w.engine(c.EngineID).UsualPermission, unsent: true}
				}
			}
		}, nil
	})
}

func (w *window) pick(i int) {
	p := w.page
	if p == nil || i > len(p.items)+1 {
		return
	}
	if i == 0 {
		w.openFilesFor(filepath.Dir(p.folder), p.choosing, p.want)
		return
	}
	if i == len(p.items)+1 {
		if !p.choosing {
			return
		}
		if p.want != nil {
			p.want.take(p.folder)
			return
		}
		w.goOnIn(p.folder)
		return
	}
	item := p.items[i-1]
	if item.Folder {
		w.openFilesFor(item.Path, p.choosing, p.want)
		return
	}
	if p.want != nil {
		p.want.take(item.Path)
		return
	}
	if p.mention { // the text names the file, and the file goes along
		p.find.Set("")
		if p.nameFile {
			if before := w.draft.Before(); before != "" && !strings.HasSuffix(before, " ") && !strings.HasSuffix(before, "\n") {
				w.draft.Insert(" ")
			}
			w.draft.Insert("@")
		}
		w.draft.Insert(item.Name + " ")
	}
	w.closePage()
	w.attach(item.Path, filepath.Base(item.Name))
}

// present is the choice with what is usual in the place of what was not chosen:
// the first engine, its usual model, and the usual effort of that.
func (w *window) present() Choice {
	c := w.choice
	if c.EngineID == "" && len(w.engines) > 0 {
		c.EngineID = w.engines[0].ID
	}
	return w.whole(c)
}

// chosen is the present engine, model and effort, empty when they are not known.
func (w *window) chosen() (Engine, Model, Effort) { return w.chosenIn(w.present()) }

func (w *window) chosenIn(c Choice) (Engine, Model, Effort) {
	e := w.engine(c.EngineID)
	m := e.model(c.ModelID)
	return e, m, m.effort(c.Effort)
}

func (w *window) engine(id string) Engine {
	for _, e := range w.engines {
		if e.ID == id {
			return e
		}
	}
	return Engine{}
}

func (e Engine) model(id string) Model {
	for _, m := range e.Models {
		if m.ID == id {
			return m
		}
	}
	return Model{}
}

// name is the name of a model, also of one that stands for another one now.
func (m Model) name() string {
	if m.Stands == "" || m.Stands == m.Name {
		return m.Name
	}
	return m.Name + ", now " + m.Stands
}

func (m Model) effort(id string) Effort {
	for _, e := range m.Levels {
		if e.ID == id {
			return e
		}
	}
	return Effort{}
}

func (w *window) engineName() string {
	e, m, effort := w.chosen()
	if w.choice.EngineID != "" && (e.ID == "" || m.ID == "" && w.choice.ModelID != "") {
		n := w.nameParts(w.present()) // the list does not say it yet, but the choice does
		return inWords(n.Engine, n.Model, effort.Name)
	}
	if len(w.engines) == 0 && w.listing > 0 {
		return "Looking for the engines"
	}
	return strings.Join(slices.DeleteFunc([]string{e.Name, m.name(), effort.Name}, func(s string) bool { return s == "" }), " ")
}

// pageKey is what a key does while a page is open. Every key has a click beside it.
func (w *window) pageKey(e device.Event) {
	p := w.page
	if p.written() && e.Kind != device.Escape && e.Kind != device.PageUp && e.Kind != device.PageDown {
		width := p.fieldWidth(w)
		switch e.Kind {
		case device.Enter:
			if p.sheet.enter != nil {
				p.sheet.enter()
			}
		case device.NewLine:
			p.sheet.field.Insert("\n")
		case device.Up:
			p.sheet.field.Up(width)
		case device.Down:
			p.sheet.field.Down(width)
		default:
			edit(p.sheet.field, e, width)
		}
		return
	}
	switch e.Kind {
	case device.Escape:
		w.closePage()
	case device.Up:
		p.move(-1)
	case device.Down:
		p.move(1)
	case device.PageUp:
		p.scroll(-max(w.frame.PageRoom-1, 1))
	case device.PageDown:
		p.scroll(max(w.frame.PageRoom-1, 1))
	case device.Enter:
		if !p.keys {
			p.move(0) // show first what would be pressed
		} else if p.selected < len(p.shown) && p.shown[p.selected].ID != "" && !p.shown[p.selected].Off {
			w.act(p.shown[p.selected].ID)
		}
	default:
		if p.ofEngines() || p.kind == sheetPage && p.sheet.look == nil {
			return
		}
		if p.mention && !p.nameFile && e.Kind == device.Backspace && p.find.String() == "" { // the @ itself goes
			w.closePage()
			w.draft.Backspace()
			return
		}
		before := p.find.String()
		e.Text = strings.Join(strings.FieldsFunc(e.Text, func(r rune) bool { return r == '\n' || r == '\r' }), " ")
		edit(&p.find, e, 1<<30)
		if p.find.String() == before {
			return
		}
		p.selected, p.first, p.keys = 0, 0, true
		switch p.kind {
		case conversationsPage:
			w.search()
		case filesPage:
			w.mentioned()
		case sheetPage:
			p.sheet.look(p.find.String())
		}
	}
}

// written reports whether a text is being written on the page.
func (p *page) written() bool { return p.sheet != nil && p.sheet.field != nil }

func (p *page) fieldWidth(w *window) int {
	return max(screen.PageText(w.cols, p.sheet.wide, w.placed())-3, 2) // its mark and the cursor
}

// scroll moves what is seen of the rows.
func (p *page) scroll(by int) { p.first = max(p.first+by, 0) }

// move moves the row the keys stand on, past what cannot be pressed. The first
// key only shows it.
func (p *page) move(by int) {
	can := func(i int) bool { return p.shown[i].ID != "" && !p.shown[i].Off && !p.shown[i].Words }
	if !p.keys || by == 0 {
		p.keys = true
		for i := range p.shown {
			if j := (p.selected + i) % len(p.shown); can(j) {
				p.selected, p.show = j, j
				return
			}
		}
		return
	}
	step := 1
	if by < 0 {
		step = -1
	}
	for i := p.selected + step; i >= 0 && i < len(p.shown); i += step {
		if can(i) {
			p.selected, p.show = i, i
			if by -= step; by == 0 {
				return
			}
		}
	}
}

// marked is the row of the present choice, -1 when there is none.
func (p *page) marked(w *window) int {
	if p.kind == enginesPage && (p.ofSecond || w.paired()) {
		return -1 // the rows about the two stand at the top
	}
	return slices.IndexFunc(p.view(w, actions.Now{}).Rows, func(r screen.Row) bool { return r.Mark })
}

// view is the page as the screen shows it.
func (p *page) view(w *window, now actions.Now) *screen.Page {
	v := &screen.Page{Back: true, First: p.first, Show: p.show, Pointer: -1}
	row := func(id, label, note string) {
		v.Rows = append(v.Rows, screen.Row{Button: screen.Button{ID: id, Label: label}, Note: note})
	}
	none := ""
	switch p.kind {
	case menuPage:
		v.Title, v.Back, v.Find, none = "Actions", false, true, "Nothing found. Try another word."
		menu := actions.Menu(now)
		if w.needs.Tree.Open != nil {
			menu = append([]actions.Entry{{ID: architecture, Label: "Architecture"}}, menu...)
		}
		if w.paired() {
			menu = append([]actions.Entry{{ID: recipients, Label: "Message recipients"}}, menu...)
		}
		for _, a := range actions.Search(menu, p.find.String()) {
			v.Rows = append(v.Rows, screen.Row{Button: screen.Button{ID: a.ID, Label: a.Label}, Note: a.Note, Off: a.Off, Locked: a.Locked})
		}
	case conversationsPage:
		v.Title, v.Find, none = "Conversations", true, "No conversations yet."
		if p.find.String() != "" {
			none = "Nothing found."
		}
		if w.needs.Elsewhere != nil && p.find.String() == "" {
			row(numbered(talksElsewhere, 0), "Conversations held outside Marshal", "")
			v.Rows[0].Push = true
		}
		for i, c := range p.conversations {
			title := c.Title
			if strings.TrimSpace(title) == "" {
				title = "Untitled"
			}
			note := cmp.Or(w.noteOf(c.ID), c.Note)
			if c.Pinned {
				note = strings.TrimSpace(note + "  kept at the top")
			}
			row(numbered(openConversation, i), title, strings.TrimSpace(note+"  "+w.clock(c.At)))
			v.Rows[len(v.Rows)-1].Mark = c.ID != "" && c.ID == w.main.conversation
			v.Rows[len(v.Rows)-1].Side = w.aboutButton(i, c)
		}
	case enginesPage:
		v.Title, none = "Model and effort", "No engine is ready."
		engine, model, present := w.chosen()
		if v.Rows = w.pairRows(p); p.ofSecond {
			engine, model, present = w.chosenIn(w.second)
		}
		for i, e := range w.engines {
			if len(v.Rows) > 0 {
				v.Rows = append(v.Rows, screen.Row{Words: true})
			}
			v.Rows = append(v.Rows, screen.Row{Button: screen.Button{Label: e.Name}, Head: true})
			if p.ofSecond && e.AsSecond != "" {
				for _, r := range words(oneLine(e.AsSecond), screen.Normal, 2, screen.PageText(w.cols, false, w.placed())) {
					v.Rows = append(v.Rows, r.Row)
				}
			}
			for j, m := range e.Models {
				row(numbered(numbered(chooseModel, i)+".", j), m.Name, "")
				v.Rows[len(v.Rows)-1].Mark = e.ID == engine.ID && m.ID == model.ID
				if last := &v.Rows[len(v.Rows)-1]; last.Mark && !p.ofSecond && !w.paired() && w.needs.Two.Choose != nil && w.addBeside() {
					last.Side = addButton
				}
				if m.Stands != "" && m.Stands != m.Name {
					v.Rows[len(v.Rows)-1].Note = "now " + m.Stands
				}
				if taken := w.taken(p, e.ID, m.ID); taken != "" {
					v.Rows[len(v.Rows)-1].Off, v.Rows[len(v.Rows)-1].Note = true, taken
				}
				if p.ofSecond && e.NotSecond {
					v.Rows[len(v.Rows)-1].Off = true
				}
			}
			if len(e.Models) == 0 {
				sentence := "It has not told its models."
				if w.listing > 0 {
					sentence = cmp.Or(w.setup, "Its models are still being asked for.")
				}
				for _, r := range words(sentence, screen.Quiet, 2, screen.PageText(w.cols, false, w.placed())) {
					v.Rows = append(v.Rows, r.Row)
				}
			}
		}
		if len(model.Levels) > 0 {
			v.Rows = append(v.Rows, screen.Row{Words: true}, screen.Row{Button: screen.Button{Label: "Effort"}, Head: true})
			for i, effort := range model.Levels {
				row(numbered(chooseEffort, i), effort.Name, "")
				v.Rows[len(v.Rows)-1].Mark = effort == present
			}
		} else if engine.Coming && model.ID != "" {
			v.Rows = append(v.Rows, screen.Row{Words: true}, screen.Row{Button: screen.Button{Label: "Effort"}, Head: true})
			for _, r := range words("What this model offers is still being asked for.", screen.Quiet, 2, screen.PageText(w.cols, false, w.placed())) {
				v.Rows = append(v.Rows, r.Row)
			}
		}
		if !p.waiting || len(w.engines) > 0 { // else all of them would be missing
			v.Rows = append(v.Rows, w.missingRows()...)
		}
	case permissionsPage:
		v.Title, none = "Permissions", "The permissions are not known yet."
		v.Rows = w.permissionRows(w.engine(w.present().EngineID))
	case filesPage:
		v.Title, v.Back, v.Find = "Files in "+filepath.Base(p.folder), false, true
		if p.choosing {
			v.Title = "Folder " + filepath.Base(p.folder)
		} else if p.mention {
			v.Title = "A file of this project"
		}
		button := "Work in this folder"
		if p.want != nil {
			v.Title, v.Back = p.want.title+": "+filepath.Base(p.folder), true
			button = p.want.button
		}
		find := strings.TrimSpace(p.find.String())
		if find == "" && !p.mention {
			if !p.choosing && p.want == nil {
				v.Rows = append(v.Rows, w.extras()...)
			}
			if p.choosing {
				row(numbered(pickFile, len(p.items)+1), button, "")
				v.Rows[0].Push = true
			}
			row(numbered(pickFile, 0), "..", "the folder above")
		}
		none = "Nothing found."
		for n, i := range p.fitting(find) {
			if n == filesMost && p.mention {
				v.Remark = "More files are available through Find."
				break
			}
			note := ""
			if p.items[i].Folder {
				note = "folder"
			}
			row(numbered(pickFile, i+1), p.items[i].Name, note)
		}
	case sheetPage:
		p.viewSheet(w, v)
	}
	if v.Find {
		v.FindText = p.find.String()
		v.FindCol = p.find.Lines(1 << 30).Col
	}
	unlisted := p.kind == enginesPage && p.failed != "" && len(w.engines) == 0
	switch {
	case unlisted && len(v.Rows) > 0: // they say why
	case unlisted && w.stating > 0:
		v.Remark = "One moment…"
	case p.failed != "":
		v.Remark, v.RemarkBad = p.failed, true
	case p.waiting && len(v.Rows) <= 1:
		v.Remark = "One moment…"
		if p.ofEngines() && w.setup != "" {
			v.Remark = w.setup
		}
	case len(v.Rows) == 0 || p.kind == conversationsPage && len(p.conversations) == 0:
		v.Remark = none
	}
	v.WrapButtons(screen.PageText(w.cols, v.Wide, w.placed()))
	p.shown = v.Rows
	p.selected = min(p.selected, max(len(v.Rows)-1, 0))
	if p.keys && len(v.Rows) > 0 {
		if r := v.Rows[p.selected]; r.ID == "" || r.Off || r.Words {
			p.move(0)
		}
		v.Pointer, v.Show = p.selected, p.show
	}
	return v
}
