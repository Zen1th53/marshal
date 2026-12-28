package terminal

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/answers"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// Two models in one conversation: the lead is its Marshal, the second advises it. The lead
// is the choice of the window, as when it is alone. While both speak, the reply of the
// second is a talk of its own beside the conversation; when the turn has ended it becomes
// a part of it.

const (
	recipients = "recipients"
	whoAnswers = "to."      // the place in answers.All
	stopOne    = "stopone." // 1 is the second
	letLeadAct = "act."     // the key of the facts of the second's reply
	goOnAlone  = "alone."   // the key of its entry, and 1 when the second goes on
	pairButton = "pair."    // see below
)

// The buttons over the list of the models.
const (
	addSecond = iota
	listLead
	listSecond
	removeSecond
	swapPair
)

// head is the name over a reply.
type head struct {
	choice Choice
	name   string // engine and model
	second bool
	// answered is the model that the facts of the reply name, "" while they name none. It
	// can be another one than the chosen one.
	answered string
}

func (h head) text() string {
	part := "the lead"
	if h.second {
		part = "the second"
	}
	return h.name + between + part
}

// facts names who wrote a reply when its own facts do not.
func (h head) facts(f Facts) Facts {
	f.Engine, f.Model = cmp.Or(f.Engine, h.choice.EngineID), cmp.Or(f.Model, h.choice.ModelID)
	return f
}

func (w *window) headOf(c Choice, second bool) *head {
	n := w.nameParts(c)
	return &head{choice: c, name: cmp.Or(inWords(n.Engine, n.Model), "The other model"), second: second}
}

// answeredBy names a reply by the model that has answered.
func (w *window) answeredBy(h head, model string) head {
	if model == "" {
		return h
	}
	h.answered = model
	n := w.nameParts(h.choice)
	_, model = w.named(h.choice.EngineID, w.stoodFor(Facts{Engine: h.choice.EngineID, Model: model}))
	h.name = inWords(n.Engine, model)
	return h
}

// headAnswered names the reply that is coming in a talk by the model that has answered,
// over each of its parts.
func (w *window) headAnswered(k *talk, t *turn, model string) {
	if t.by == nil || model == "" {
		return
	}
	h := w.answeredBy(*t.by, model)
	t.by = &h
	for i := len(k.entries) - 1; i >= 0; i-- {
		e := &k.entries[i]
		if e.Kind == screen.You && e.Note == "" { // an earlier turn
			return
		}
		if old, ok := k.heads[e.Key]; ok && old.second == h.second {
			k.heads[e.Key] = h
			if text := h.text(); text != e.Text {
				e.Text = text
				e.Rev++
			}
		}
	}
}

// nameParts are the names of a choice, also of one that is not in the list of engines now.
func (w *window) nameParts(c Choice) answers.Name {
	c = w.whole(c)
	engine, model := w.named(c.EngineID, w.stoodFor(Facts{Engine: c.EngineID, Model: c.ModelID}))
	return answers.Name{Engine: engine, Model: model}
}

func (w *window) addHead(k *talk, h head, at string) {
	e := w.add(k, screen.Entry{Kind: screen.Named, Second: h.second, Text: h.text(), At: at})
	if k.heads == nil {
		k.heads = map[int]head{}
	}
	k.heads[e.Key] = h
}

// renameHead writes a name again after the list of the engines has come.
func (w *window) renameHead(k *talk, e *screen.Entry) {
	h, ok := k.heads[e.Key]
	if !ok {
		return
	}
	h = w.answeredBy(*w.headOf(h.choice, h.second), h.answered)
	if t := k.turn; t != nil && t.by != nil && t.by.choice == h.choice && t.by.answered == h.answered {
		t.by = &h
	}
	if text := h.text(); text != e.Text {
		k.heads[e.Key], e.Text = h, text
		e.Rev++
	}
}

// paired reports whether two models are chosen.
func (w *window) paired() bool { return w.second.EngineID != "" }

// all is everything that stands in a talk, with the reply that comes beside it.
func (k *talk) all() []screen.Entry {
	if k.beside == nil {
		return k.entries
	}
	return slices.Concat(k.entries, k.beside.entries)
}

// holds is the talk itself or the one beside it, whichever has the entry.
func (k *talk) holds(key int) *talk {
	if b := k.beside; b != nil && b.entry(key) != nil {
		return b
	}
	return k
}

// join puts the reply that came beside a talk at its end.
func (k *talk) join(b *talk) {
	middle := len(k.entries)
	k.entries = append(k.entries, b.entries...)
	if !k.turn.unasked {
		k.markColumns(middle)
	}
	k.facts, k.buttons = merged(k.facts, b.facts), merged(k.buttons, b.buttons)
	k.signIns, k.heads = merged(k.signIns, b.signIns), merged(k.heads, b.heads)
	k.exchanges = merged(k.exchanges, b.exchanges)
	k.beside = nil
}

// markColumns keeps both replies together, including messages added during the turn.
func (k *talk) markColumns(middle int) {
	first := middle
	for first > 0 {
		e := k.entries[first-1]
		if e.Kind == screen.You && e.Note == "" {
			break
		}
		first--
	}
	if first == middle || k.entries[first].Kind != screen.Named || k.entries[first].Second {
		return
	}
	for i := first; i < middle; i++ {
		k.entries[i].Column = 1
	}
	for i := middle; i < len(k.entries); i++ {
		k.entries[i].Column = 2
	}
}

func merged[V any](a, b map[int]V) map[int]V {
	if a == nil {
		return b
	}
	for key, v := range b {
		a[key] = v
	}
	return a
}

// asks prepares a turn that has just begun for the one or two models that answer it.
func (w *window) asks(k *talk, t *turn, lead, second Choice, to Who) {
	if second.EngineID == "" {
		return
	}
	first, other := to.Asks()
	if lead.EngineID == "" { // nobody has said it
		lead = w.present()
	}
	at := w.clock(t.since)
	t.by = w.headOf(lead, false)
	if first {
		w.addHead(k, *t.by, at)
	} else {
		t.unasked, t.ended = true, true
	}
	if other {
		w.putBeside(k, t, second, at)
	}
}

func (w *window) putBeside(k *talk, t *turn, second Choice, at string) *talk {
	b := &talk{turn: &turn{silent: true, told: t.told, cancel: func() {}, since: t.since, shown: t.shown, followed: t.followed, stopped: t.stopped, by: w.headOf(second, true)}}
	w.addHead(b, *b.turn.by, at)
	k.beside = b
	return b
}

// takeSecond puts one event of the second's reply on the screen. It only advises: what
// it asks is answered by Marshal, and what it tells of its mode and its memory is not
// about the conversation.
func (w *window) takeSecond(k *talk, t *turn, e Event) {
	b := k.beside
	if b == nil {
		if t.by == nil { // nobody has said that there are two
			t.by = w.headOf(w.present(), false)
		}
		b = w.putBeside(k, t, w.second, w.clock(w.now()))
	}
	switch e.Kind {
	case Question, Answered, PermissionChanged, Context, AddedMessage:
		return
	case Progress:
		if !b.turn.ended {
			b.turn.hears(b, e, w.now())
			b.turn.hint = oneLine(e.Text)
		}
		return
	}
	e.Second, e.Conversation, e.Turn = false, "", ""
	w.take(b, b.turn, e)
}

// fellSilent says which of the two gave no reply, and offers to go on with the other. In a
// discussion nothing is said: the lines of the exchange and of the failure tell what
// happened, and the other one has not answered in its place. The offer stands under them.
func (w *window) fellSilent(k *talk, t *turn, s silence) {
	if t.by == nil || !w.paired() {
		return
	}
	w.moved = w.now()
	other := w.second
	if t.by.second {
		other = w.present()
	}
	if t.held { // the engine was not asked
		return
	}
	var e *screen.Entry
	if t.openAt != 0 { // an exchange has been drawn in this turn
		e = k.entry(w.lastKey)
	} else {
		e = w.say(k, screen.Entry{Kind: screen.Facts, Text: s.text()})
		s.key = e.Key
		w.silent = append(w.silent, s)
	}
	if b := w.main.beside; b != nil && b.trouble && w.main.trouble {
		w.dropOffers() // neither of them has answered
		return
	}
	if e == nil { // nothing was said for the offer to stand under
		return
	}
	alone := "0"
	if !t.by.second {
		alone = "1"
	}
	n := w.nameParts(other)
	w.offer(e, screen.Button{ID: numbered(goOnAlone, e.Key) + "." + alone, Label: "Go on with " + inWords(n.Engine, n.Model) + " only"})
}

// offer adds buttons that count for as long as the two models stay as they are and
// nothing else is said.
func (w *window) offer(e *screen.Entry, buttons ...screen.Button) {
	e.Choices = append(slices.Clone(e.Choices), buttons...)
	e.Rev++
	w.offers = append(w.offers, e.Key)
}

func (w *window) dropOffers() {
	for _, key := range w.offers {
		if e := w.main.entry(key); e != nil {
			e.Choices = slices.DeleteFunc(slices.Clone(e.Choices), func(b screen.Button) bool {
				return strings.HasPrefix(b.ID, letLeadAct) || strings.HasPrefix(b.ID, goOnAlone) || b.ID == numbered(pairButton, swapPair)
			})
			e.Rev++
			w.moved = w.now()
		}
	}
	w.offers = nil
}

// offerAdvice puts the two buttons under a reply of the second. One that broke off is no
// advice to act on.
func (w *window) offerAdvice(key int, whole bool) {
	e := w.main.entry(key)
	if e == nil || !w.paired() {
		return
	}
	var buttons []screen.Button
	if whole && w.advice(key) != "" {
		buttons = append(buttons, screen.Button{ID: numbered(letLeadAct, key), Label: "Let the lead act on this"})
	}
	w.offer(e, append(buttons, screen.Button{ID: numbered(pairButton, swapPair), Label: "Swap"})...)
}

// letLeadAct sends advice of the second to the lead as the next message.
func (w *window) letLeadAct(key int) {
	text := w.advice(key)
	if text == "" || !w.paired() || !slices.Contains(w.offers, key) {
		return
	}
	if w.busy {
		w.notice = "One moment, something is being changed."
		return
	}
	author := w.writerOf(key)
	w.dropOffers()
	w.sendMessage(Message{Text: "Act on this advice of " + author + ":\n\n" + text, To: OnlyLead})
}

// writerOf is the name over the reply of the adviser that has the entry with that key.
func (w *window) writerOf(key int) string {
	k := w.main.holds(key)
	name := ""
	for _, e := range k.entries {
		if h, ok := k.heads[e.Key]; ok && h.second {
			name = h.name
		}
		if e.Key == key {
			break
		}
	}
	return name
}

// withSecond says in a message which second model there is and who answers.
func (w *window) withSecond(m Message) Message {
	if m.Second = w.second; !w.paired() {
		m.To, m.Discuss = Both, false
	} else {
		m.Second = w.whole(w.second)
	}
	return m
}

// secondOf is the second model a conversation goes on with.
func (w *window) secondOf(past []Past) Choice {
	if w.needs.Two.Choose != nil {
		for _, p := range slices.Backward(past) {
			if p.FromUser {
				return p.Second
			}
		}
	}
	return Choice{}
}

// leadFirst puts the reply of the lead before that of the second, whichever ended first.
func leadFirst(past []Past) []Past {
	if !slices.ContainsFunc(past, func(p Past) bool { return p.BySecond }) {
		return past
	}
	past = slices.Clone(past)
	for from := 0; from < len(past); from++ {
		to := from
		for to < len(past) && !past[to].FromUser {
			to++
		}
		slices.SortStableFunc(past[from:to], func(a, b Past) int {
			switch {
			case a.BySecond == b.BySecond:
				return 0
			case b.BySecond:
				return -1
			}
			return 1
		})
		from = to
	}
	return past
}

// setPair chooses both models, for this conversation only.
func (w *window) setPair(lead, second Choice) {
	if w.busy {
		w.notice = "One moment, something is being changed."
		return
	}
	lead.Permission = w.modeFor(lead.EngineID)
	w.takePair(lead, second)
	w.tellPair()
}

// modeFor is the permission mode in which an engine leads: the one that is shown when it
// leads already, the one it had when it led this conversation before, or its usual one.
func (w *window) modeFor(engine string) string {
	if engine == w.present().EngineID {
		return w.permission().ID
	}
	return cmp.Or(w.modes[engine], w.engine(engine).UsualPermission)
}

func (w *window) takePair(lead, second Choice) {
	now := w.present()
	mode := lead.Permission
	lead.Permission, second.Permission, now.Permission = "", "", ""
	if lead != now {
		if lead.EngineID != now.EngineID {
			if w.modes == nil {
				w.modes = map[string]string{}
			}
			w.modes[now.EngineID] = w.permission().ID
		}
		if lead.EngineID != now.EngineID || lead.ModelID != now.ModelID {
			w.who = Both // "only the lead" would be another one now
		}
		allowed := w.allowed
		lead.Permission = mode
		w.goesOn(lead)
		if lead.EngineID == now.EngineID {
			w.allowed = allowed
		}
	}
	w.choosing = false
	if w.second = second; !w.paired() {
		w.who, w.discuss = Both, false
	}
	w.pairs++
	w.moved = w.now()
	w.dropOffers()
}

// tellPair keeps the models with the conversation, one change after the other, so that
// every window sends to the same. The next message carries them too, so nothing waits for it.
func (w *window) tellPair() {
	id := w.main.conversation
	if w.needs.Two.Choose == nil {
		return
	}
	if id == "" { // the first message has said another one already when its reply is coming
		w.untold = w.main.turn != nil
		return
	}
	lead, second := w.shown(), w.second
	if w.paired() {
		second = w.whole(second)
	} else { // a mode that nobody chose here is not named: it stays as it is
		lead.Permission = w.permissionID()
	}
	w.telling = append(w.telling, func() error { return w.needs.Two.Choose(w.ctx, id, lead, second) })
	if len(w.telling) == 1 {
		w.tellNext()
	}
}

func (w *window) tellNext() {
	tell := w.telling[0]
	w.later(func() func() {
		err := tell()
		return func() {
			if w.telling = w.telling[1:]; err != nil {
				w.notice = "The choice could not be kept yet. Your next message carries it."
			}
			if len(w.telling) > 0 {
				w.tellNext()
			}
			w.hearAgain()
		}
	})
}

// hearPair takes over what was chosen for this conversation. While a choice made here is
// on its way, the last word is awaited.
func (w *window) hearPair(n News) {
	if n.Conversation != w.main.conversation {
		return
	}
	if w.needs.Two.Choose == nil { // two are not known here, but the lead is
		n.Second = Choice{}
	}
	if len(w.telling) > 0 || w.busy {
		w.heard = &n
		return
	}
	lead, second, now := n.Lead, n.Second, w.present()
	mode := lead.Permission
	lead.Permission, second.Permission, now.Permission = "", "", ""
	if lead.EngineID == "" {
		lead = now
	}
	if w.whole(lead) == now && w.whole(second) == w.whole(w.second) {
		return // it was chosen here
	}
	lead.Permission = cmp.Or(mode, w.modeFor(lead.EngineID))
	w.takePair(lead, second)
}

// hearAgain takes over what was heard while a choice was on its way here.
func (w *window) hearAgain() {
	if n := w.heard; n != nil && len(w.telling) == 0 && !w.busy {
		w.heard = nil
		w.hearPair(*n)
	}
}

// swap makes the second the lead from the next message on.
func (w *window) swap() {
	if !w.paired() {
		return
	}
	if t := w.main.turn; t != nil && !t.ended {
		w.notice = "The lead is still at work. Swap when its reply has ended."
		return
	}
	lead := w.present()
	n, second := w.nameParts(w.second), w.engine(lead.EngineID)
	if second.NotSecond {
		w.notice = cmp.Or(oneLine(second.AsSecond), second.Name+" cannot be the second model.")
		return
	}
	w.setPair(w.second, lead)
	if !w.busy {
		w.notice = strings.TrimSpace(inWords(n.Engine, n.Model) + " leads from the next message on. " + oneLine(second.AsSecond))
	}
}

// goOnAlone leaves one of the two out.
func (w *window) goOnAlone(second bool) {
	if !w.paired() {
		return
	}
	lead := w.present()
	if second {
		lead = w.second
	}
	w.setPair(lead, Choice{})
}

// stopButton is the Stop of one of the two replies.
func (w *window) stopButton(k *talk) screen.Button {
	if t := k.turn; w.needs.Two.Stop == nil || w.main.turn.id == "" || w.main.conversation == "" || t.stopped || t.ending || t.ended {
		return screen.Button{}
	}
	i := 0
	if k.turn.by.second {
		i = 1
	}
	return screen.Button{ID: numbered(stopOne, i), Label: "Stop this one"}
}

func (w *window) stopOne(second bool) {
	k := w.main
	if second {
		k = k.beside
	}
	if k == nil || k.turn == nil || k.turn.by == nil || w.stopButton(k).ID == "" {
		return
	}
	t, id, turnID := k.turn, w.main.conversation, w.main.turn.id
	t.ending, w.moved = true, w.now()
	w.later(func() func() {
		err := w.needs.Two.Stop(w.ctx, id, turnID, second)
		return func() {
			if err != nil && k.turn == t && !t.ended {
				t.ending = false
				w.notice = "This reply could not be stopped."
			}
		}
	})
}

// whoButtons choose who answers the message in the box.
func (w *window) whoButtons() [][]screen.Button {
	if !w.paired() {
		return nil
	}
	var ways [][]screen.Button
	for _, labels := range answers.Labels(w.nameParts(w.present()), w.nameParts(w.second)) {
		var way []screen.Button
		for i, label := range labels {
			way = append(way, screen.Button{ID: numbered(whoAnswers, i), Label: label})
		}
		ways = append(ways, way)
	}
	return ways
}

// secondPart is the second model in the last line.
func (w *window) secondPart() screen.Part {
	n := w.nameParts(w.second)
	_, _, effort := w.chosenIn(w.whole(w.second))
	return screen.Part{Text: "+ " + inWords(n.Engine, n.Model, effort.Name), Keep: true,
		Shorter: []string{"+ " + inWords(n.Engine, n.Model), "+ " + cmp.Or(n.Model, n.Engine)}}
}

// pairRows stand over the list of the models: the button that adds a second one or, with
// two, which of them the list below is for.
func (w *window) pairRows(p *page) []screen.Row {
	if w.needs.Two.Choose == nil || len(w.engines) == 0 {
		return nil
	}
	button := func(what int, label string) screen.Button {
		return screen.Button{ID: numbered(pairButton, what), Label: label}
	}
	if !w.paired() && !p.ofSecond {
		if w.addBeside() {
			return nil
		}
		return []screen.Row{{Button: addButton, Push: true}}
	}
	name := func(c Choice) string {
		n := w.nameParts(c)
		_, _, effort := w.chosenIn(w.whole(c))
		return inWords(n.Engine, n.Model, effort.Name)
	}
	second, remove := "choose it below", "Leave it"
	if w.paired() {
		second, remove = name(w.second), "Remove"
	}
	rows := []screen.Row{{Button: screen.Button{Label: "A lead and an adviser"}, Head: true},
		{Button: button(listLead, "The lead: "+name(w.present()))},
		{Button: button(listSecond, "The second: "+second), Side: button(removeSecond, remove)}}
	if w.paired() {
		rows = append(rows, screen.Row{Button: button(swapPair, "Swap"), Push: true})
	}
	width := screen.PageText(w.cols, false, w.placed())
	say := func(text string, tone screen.Tone) {
		for _, r := range words(text, tone, 0, width) {
			rows = append(rows, r.Row)
		}
	}
	say("The second is the adviser: it advises the lead before the work and looks at it after.", screen.Quiet)
	say("It may change no file: Marshal opens its engine in reading mode, where there is one, and says no to every change it asks for.", screen.Quiet)
	if e := w.engine(w.second.EngineID); w.paired() && !p.ofSecond && e.AsSecond != "" { // else it stands in the list
		say(oneLine(e.AsSecond), screen.Normal)
	}
	if p.ofSecond {
		say("Below you choose the second.", screen.Quiet)
	} else {
		say("Below you choose the lead.", screen.Quiet)
	}
	return rows
}

var addButton = screen.Button{ID: numbered(pairButton, addSecond), Label: "Add a second model"}

// addBeside reports whether the button that adds a second model has room beside the
// chosen one, where it is seen however long the list is.
func (w *window) addBeside() bool {
	_, m, _ := w.chosen()
	return m.ID != "" && screen.PageText(w.cols, false, w.placed()) >= 50
}

func (w *window) pressPair(what int) {
	p := w.page
	if p != nil && p.kind != enginesPage {
		p = nil
	}
	switch {
	case what == swapPair:
		w.swap()
		return
	case p == nil:
		return
	case what == removeSecond && w.paired():
		w.goOnAlone(false)
		if w.paired() {
			return
		}
	}
	p.ofSecond = what == addSecond || what == listSecond
	p.first, p.show, p.selected, p.keys, w.moved = 0, -1, 0, false, w.now()
}

// taken says that a model is the other one of the two already, "" when it is not.
func (w *window) taken(p *page, engine, model string) string {
	other, name := w.second, "the second"
	if p.ofSecond {
		other, name = w.present(), "the lead"
	}
	if other.EngineID == engine && w.whole(other).ModelID == model && (p.ofSecond || w.paired()) {
		return name
	}
	return ""
}

func (w *window) chooseSecond(engine, model int) {
	e := w.engines[engine]
	m := e.Models[model]
	if e.NotSecond || w.taken(w.page, e.ID, m.ID) != "" {
		return
	}
	c := Choice{EngineID: e.ID, ModelID: m.ID}
	if m.effort(w.second.Effort).ID != "" {
		c.Effort = w.second.Effort
	}
	w.setPair(w.present(), w.whole(c))
}

func (w *window) effortOfSecond(i int) {
	c := w.whole(w.second)
	if _, m, _ := w.chosenIn(c); i < len(m.Levels) {
		c.Effort = m.Levels[i].ID
		w.setPair(w.present(), c)
	}
}

// recipientsForDraft keeps painting, cursor movement and pointer placement on the same grid.
func (w *window) recipientsForDraft() screen.Writing {
	return screen.Writing{Who: w.whoButtons(), WhoNow: answers.At(w.who, w.discuss), Opener: screen.Button{ID: recipients}, Choosing: w.choosing, Highlight: w.highlight}
}
