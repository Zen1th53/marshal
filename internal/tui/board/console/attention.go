package console

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rivo/uniseg"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

// AttentionID travels back to the controller intact. Never display or log it.
// Call and Tree are the source occurrence and reviewed tree when applicable.
type AttentionID struct {
	Kind, Revision, Binding, Call, Tree string
	Expires                             time.Time
}

// AttentionFile holds one already redacted splitDiffFiles page.
type AttentionFile struct{ Name, Diff string }

// AttentionItem is an immutable boardDecisionCard projection. Attach files
// only from the same reviewed snapshot. Preserve the controller's queue order.
type AttentionItem struct {
	Card       vm.Decision
	Call, Tree string
	Expires    time.Time
	Files      []AttentionFile
	// Offer marks a card that holds up no work: it gives its place to one that does.
	Offer bool
	// Clickable permits a single click on a visible answer. A card with buttons
	// of its own leaves it out.
	Clickable bool
	// Where says how to answer what this card has no key for.
	Where string
	// Urgent is a question that ends by itself soon: it comes to the front once.
	Urgent  bool
	request *model.InboxItem
}

// AttentionDecision adapts a board card, including the exact inbox request
// returned by Workspace.inboxItemFor. A withdrawn request leaves the queue.
func AttentionDecision(d vm.Decision, lookup func(string) (model.InboxItem, bool)) (AttentionItem, bool) {
	it := AttentionItem{Card: d}
	if d.Kind == "inbox" {
		if lookup == nil {
			return AttentionItem{}, false
		}
		r, ok := lookup(d.Revision)
		if !ok {
			return AttentionItem{}, false
		}
		it.request = &r
		it.Call = r.Request.SourceOccurrence
		if r.Request.ReadOncePath != "" {
			it.Expires = time.Unix(0, r.Request.ReadOnceUntil)
		}
	}
	return it, true
}

func (it AttentionItem) ID() AttentionID {
	return AttentionID{it.Card.Kind, it.Card.Revision, it.Card.Binding, it.Call, it.Tree, it.Expires}
}

// AttentionWarning is a presentation-only host notice supplied by the
// controller. It never takes focus, enters the queue or gates work.
type AttentionWarning struct{ Reading, Reason, Suggestion string }

type AttentionAnswer struct {
	ID       AttentionID
	Choice   vm.Choice
	Inbox    *inbox.Decision
	Expected *permission.Request // pass alongside Inbox to decideBoundInbox
	Note     string              // what the owner wrote for a hand-in that goes back
}

type AttentionResult struct {
	Sent, Stale bool
	Feedback    string
}

// AttentionController bridges existing board handlers. Supports must opt in
// per choice. Submit must recheck the entire identity and choice at dispatch
// and retain the controller's own authority, expiry and receipt checks.
// Arm records the original event via Workspace.armKey. RouteStop delegates
// each shortcut to the existing confirmation path, including cancellation
// on intervening keys. It receives every non-editor key, even if consumed.
type AttentionController struct {
	Supports  func(AttentionID, vm.Choice) bool
	Submit    func(AttentionAnswer) AttentionResult
	Arm       func()
	RouteStop func(AttentionKey) bool
}

// Capture Target from the painted card when the key is read, before Sync.
// AttentionKey uses the literal rune or enter, esc, tab, backspace, paste,
// up, down, pgup, pgdown, ctrl+x. Deliberate is the controller's
// deliberateConfirm result for a textless Enter. Legacy reserves the event
// for an existing modal, editor, armed command or binding.
type AttentionKey struct {
	Target                    AttentionID
	Key, Paste                string
	Burst, Deliberate, Legacy bool
	// Early marks an Enter that came too soon after the question to answer it.
	Early bool
}

// Attention lives on the terminal event loop, one instance per session.
type Attention struct {
	// Aside leaves an open diff out of the card: the caller draws it with Diff.
	// Render clears it when the card needs the room itself.
	Aside bool
	// ReasonRow is the one-based row of the tool refusal editor button
	// in the last rendered card, or zero when hidden.
	ReasonRow int

	items                     []AttentionItem
	index                     int
	keys, shown, diff         bool
	file, offset, page, limit int
	painted                   []attentionOption
	optionRow                 int // the first answer's row in the painted card, -1 for none
	plannerRow                int
	reworkRows                []ReworkRow
	spots, diffSpots          []Spot
	diffRows                  []threadRow
	diffWidth                 int
	diffNamed                 bool
	choice                    vm.Choice
	input                     inbox.View
	noting                    bool // the owner writes note for choice
	note                      string
	feedback                  string
	sent, raised, seen        map[AttentionID]bool
	controller                AttentionController
	warning                   AttentionWarning
}

// Target is the identity bound to events from this frame.
func (a *Attention) Target() AttentionID {
	if !a.shown {
		return AttentionID{}
	}
	return a.current().ID()
}

func (a *Attention) current() AttentionItem {
	if len(a.items) == 0 {
		return AttentionItem{}
	}
	return a.items[a.index]
}

// Answering reports an answer that the owner has begun and not sent.
func (a *Attention) Answering() bool { return a.choice.ID != "" || a.Editing() }

// Editing reports that the owner writes a reason or an id in the card.
func (a *Attention) Editing() bool { return a.noting || a.input.WantsText() }

// Blur takes the keys off the card. A question goes; what the owner has written
// stays in the card and can be finished later.
func (a *Attention) Blur() {
	if !a.Editing() {
		a.cancel()
	}
}

func (a *Attention) cancel() {
	a.choice = vm.Choice{}
	a.input = inbox.View{}
	a.noting, a.note = false, ""
}

func (a *Attention) selectItem(i int) {
	a.cancel()
	a.index, a.file, a.offset = i, 0, 0
	a.diff, a.shown = false, false
	a.diffRows = nil
	a.feedback = ""
}

// Sync before paint and before input with fresh snapshots. A replacement
// cannot take a decision key until drawn. Keep the selected request across
// queue reordering. Only an authoritative withdrawal removes a sent item.
func (a *Attention) Sync(items []AttentionItem, now time.Time, keys bool, warning AttentionWarning, c AttentionController) {
	old := a.current()
	had := len(a.items) > 0
	known := make(map[AttentionID]bool, len(a.items))
	for _, it := range a.items {
		known[it.ID()] = true
	}
	wasSent := a.sent[old.ID()]
	answering := a.Answering()
	a.warning, a.controller = warning, c
	a.items = slices.DeleteFunc(slices.Clone(items), func(it AttentionItem) bool {
		return !it.Expires.IsZero() && !now.Before(it.Expires)
	})
	for id := range a.sent {
		if a.find(id) < 0 {
			delete(a.sent, id)
		}
	}
	i := a.find(old.ID())
	if i > 0 && old.chatKey() && !answering && !a.diff && !a.items[0].chatKey() && !known[a.items[0].ID()] {
		// A new question does not arrive behind a card that asks nothing.
		a.selectItem(0)
	} else if i < 0 || !had {
		a.selectItem(min(a.index, max(0, len(a.items)-1)))
		// Only an owner in the middle of an answer has to know that its card is
		// gone. To anyone else the line would speak of the card shown now.
		if had && answering && !wasSent && old.Card.Revision != "" && !old.Card.AnswerPending {
			a.feedback = "Request changed or closed."
		}
	} else {
		a.index = i
		cur := a.current()
		changedRequest := (old.request == nil) != (cur.request == nil) ||
			old.request != nil && cur.request != nil && old.request.Request != cur.request.Request
		if changedRequest || old.Card.Title != cur.Card.Title || old.Where != cur.Where || !slices.Equal(old.Files, cur.Files) || !slices.Equal(old.Card.Choices, cur.Card.Choices) || old.Card.AnswerPending != cur.Card.AnswerPending {
			a.selectItem(i)
		}
	}
	if keys != a.keys {
		a.shown = false
		a.Blur()
	}
	if a.choice.ID != "" && !a.available(a.choice) {
		a.cancel()
	}
	a.keys = keys
	a.yield()
	a.raise()
	if len(a.items) > 0 {
		if a.seen == nil {
			a.seen = map[AttentionID]bool{}
		}
		a.seen[a.current().ID()] = true
	}
}

// yield puts a card that holds up work in the place of one that does not, as
// soon as no answer and no diff is open. The owner can page back to the other:
// a card that was in front once does not push itself forward again.
func (a *Attention) yield() {
	for id := range a.seen {
		if a.find(id) < 0 {
			delete(a.seen, id)
		}
	}
	cur := a.current()
	// The work goes on without an adapter: its card, once it was in front, does
	// not hide the next step of an order either.
	adapter := cur.Card.Kind == "adapter" && a.seen[cur.ID()]
	if a.Answering() || a.diff || !cur.Offer && !adapter {
		return
	}
	if i := slices.IndexFunc(a.items, func(it AttentionItem) bool {
		return !a.seen[it.ID()] && (cur.Offer && !it.Offer || adapter && it.Card.Kind == "manual")
	}); i >= 0 {
		a.selectItem(i)
	}
}

// raise brings a question that ends by itself to the front the first time it
// can, never over an answer the owner has begun.
func (a *Attention) raise() {
	for id := range a.raised {
		if a.find(id) < 0 {
			delete(a.raised, id)
		}
	}
	if a.choice.ID != "" || a.current().Urgent && a.raised[a.current().ID()] {
		return
	}
	for i, it := range a.items {
		if !it.Urgent || a.raised[it.ID()] {
			continue
		}
		if a.raised == nil {
			a.raised = map[AttentionID]bool{}
		}
		a.raised[it.ID()] = true
		if i != a.index {
			a.selectItem(i)
		}
		return
	}
}

// Reopen withdraws the "sent" mark of a card whose answer was refused later, so
// that it can be answered again. why is said on the card when it is the one shown.
func (a *Attention) Reopen(id AttentionID, why string) {
	if !a.sent[id] {
		return
	}
	delete(a.sent, id)
	if len(a.items) > 0 && a.current().ID() == id {
		a.shown, a.feedback = false, why
	}
}

func (a *Attention) find(id AttentionID) int {
	return slices.IndexFunc(a.items, func(it AttentionItem) bool { return it.ID() == id })
}

func (a *Attention) available(c vm.Choice) bool {
	it := a.current()
	h := a.controller
	return it.Card.Kind != "" && it.Card.Revision != "" && !it.Card.AnswerPending && !a.sent[it.ID()] &&
		c.ID != "" && !c.Local && c.Label != "" && h.Arm != nil && h.Submit != nil && h.Supports != nil && h.Supports(it.ID(), c)
}

type attentionOption struct {
	key    string
	choice vm.Choice
	action rune
	now    bool // acts at once: it opens a page and decides nothing
	note   bool // asks what to change before it sends the work back
}

// Passive reports a single item that offers nothing to press or to follow.
func (a *Attention) Passive() bool {
	return len(a.items) == 1 && a.current().Card.Kind == "notice" && a.current().Where == "" && a.feedback == ""
}

// Holds reports whether an item of a kind that match accepts waits, shown or not.
func (a *Attention) Holds(match func(kind string) bool) bool {
	return slices.ContainsFunc(a.items, func(it AttentionItem) bool { return match(it.Card.Kind) })
}

// Page changes only the painted card, leaving any text editor in place.
func (a *Attention) Page(revision string, forward bool) bool {
	if !a.shown || len(a.items) < 2 || a.current().Card.Revision != revision || a.Editing() {
		return false
	}
	a.seen[a.current().ID()] = true
	a.selectItem(attentionStep(a.index, len(a.items), forward))
	return true
}

// OptionRows reports the complete, visible answer rows of the painted card.
func (a *Attention) OptionRows(visit func(row, width int, key string)) {
	if !a.shown || !a.current().Clickable || a.optionRow < 0 {
		return
	}
	for i, o := range a.painted {
		k, label := o.words("")
		if !a.keys && !o.numbered() {
			k = "tab " + k
		}
		visit(a.optionRow+i, uniseg.StringWidth(k+" "+label), o.key)
	}
}

// Click submits only an answer still offered by the same card. An answer that
// needs a text opens its editor instead and reports true: the card then wants
// the keys.
func (a *Attention) Click(revision, key string) (editing bool) {
	if !a.shown || !a.current().Clickable || a.current().Card.Revision != revision || a.choice.ID != "" || a.Editing() {
		return false
	}
	for _, o := range a.painted {
		if o.key != key || !a.available(o.choice) {
			continue
		}
		if o.action != 0 {
			a.input.Update([]model.InboxItem{*a.current().request})
			if !a.input.Begin(o.action) {
				return false
			}
		}
		a.feedback, a.choice, a.noting = "", o.choice, o.note
		if a.Editing() {
			a.keys = true
			a.controller.Arm()
			return true
		}
		a.submit()
		return false
	}
	return false
}

// ReviewButtons reports only the visible footer of a review recovery card.
// Body text (including tool output) can never create a clickable answer.
func (a *Attention) ReviewButtons(visit func(row, width int, answer AttentionAnswer)) {
	if !a.shown || a.optionRow < 0 || len(a.painted) == 0 {
		return
	}
	first := a.painted[0].choice
	if !(first.ID == "manual.turn" && first.Value == "review" || first.ID == "pause.continue" && strings.HasPrefix(first.Value, "pause/")) {
		return
	}
	for i, o := range a.painted {
		tab := ""
		if !a.keys {
			tab = "tab "
		}
		key, label := o.words(tab)
		visit(a.optionRow+i, uniseg.StringWidth(key+" "+label), AttentionAnswer{ID: a.Target(), Choice: o.choice})
	}
}

// Offers reports whether the painted card shows key.
func (a *Attention) Offers(key string) bool {
	return a.shown && slices.ContainsFunc(a.painted, func(o attentionOption) bool { return o.key == key })
}

// FocusReason moves a painted tool refusal into its editor. It never
// submits an answer, even if the user clicks twice.
func (a *Attention) FocusReason(revision string) bool {
	if a.Target().Revision != revision || a.choice.ID != "" || !a.Offers("r") || a.current().request == nil || a.current().request.Kind != model.InboxTool {
		return false
	}
	a.keys = true
	return a.Handle(AttentionKey{Target: a.Target(), Key: "r"})
}

// PlannerCard asks which engine is the Marshal's; PlannerChoice is one of them.
const (
	PlannerCard   = "planner"
	PlannerChoice = "planner.choose"
)

// numbered reports an answer that is chosen by its number.
func (o attentionOption) numbered() bool {
	return len(o.key) == 1 && o.key[0] >= '1' && o.key[0] <= '9' && (o.choice.ID == "card.choose" || o.choice.ID == PlannerChoice || o.choice.ID == "manual.step")
}

// Numbered reports whether the painted card has an answer with this number.
func (a *Attention) Numbered(key string) bool {
	return a.shown && slices.ContainsFunc(a.painted, func(o attentionOption) bool { return o.numbered() && o.key == key })
}

// DiffOpen reports whether the owner is looking at a diff of the card.
func (a *Attention) DiffOpen() bool { return a.diff }

// HasDiff reports whether the shown card has changes to open.
func (a *Attention) HasDiff() bool { return len(a.current().Files) > 0 }

// OpenDiff opens the changes of the shown card, as its key d does.
func (a *Attention) OpenDiff() {
	if a.HasDiff() {
		a.diff, a.offset = true, 0
	}
}

// Asks reports whether the painted card waits for the Enter of an answer.
func (a *Attention) Asks() bool { return a.shown && a.choice.ID != "" }

// Choose gives the numbered answer key, typed as a message while the card with
// this target was on screen. It reports false when that card is gone.
func (a *Attention) Choose(target AttentionID, key string) bool {
	if !a.shown || a.Target() != target {
		return false
	}
	for _, o := range a.options() {
		if o.numbered() && o.key == key && slices.Contains(a.painted, o) {
			a.feedback, a.choice = "", o.choice
			a.submit()
			return true
		}
	}
	return false
}

// chatKey reports a card that leaves a plain Enter to the Marshal chat.
func (it AttentionItem) chatKey() bool {
	return it.Card.Kind == "manual" || it.Card.Kind == "pause" || it.Card.Kind == "notice" || it.Card.Kind == "limit-low" || it.Card.Kind == "finished" || it.Card.Kind == "adapter" || it.Card.Kind == PlannerCard
}

// Only offer actions present on the card. A return is distinct from
// denying permission. The original deny route stays in the inbox.
func (a *Attention) options() []attentionOption {
	it := a.current()
	var out []attentionOption
	var ret *attentionOption
	for _, c := range it.Card.Choices {
		if !a.available(c) {
			continue
		}
		o := attentionOption{choice: c}
		switch c.ID {
		case "from-you.decide", "setting-raise.decide":
			switch c.Key {
			case "⏎/y", "y":
				o.key = "y"
			case "n":
				o.key = "n"
			}
		case "inbox.decide", "inbox.return":
			if it.request == nil || it.request.OwnerDelivery() {
				continue
			}
			switch {
			case c.ID == "inbox.return":
				if it.request.Kind == model.InboxTool {
					o.key, o.action = "r", 'r'
				} else {
					ret = &attentionOption{key: "n", choice: c, action: 'r'}
				}
			case c.Value == "allow":
				o.key, o.action = "y", 'a'
			case c.Value == "deny":
				o.key, o.action = "n", 'd'
			}
		case "old-workers.remove", "old-workers.keep", "old-workers.list",
			"pause.keep", "worker-limit.retry", "worker-limit.move", "worker-limit.wait", "worker-limit.stop",
			"limit-low.continue", "limit-low.wait", "finished.seen", "adapter.fetch", "adapter.node", "adapter.close", PlannerChoice, "manual.turn", "manual.step", "pause.continue":
			o.key = c.Key
			o.note = c.ID == "manual.turn" && c.Value == "return"
		case "card.choose":
			switch {
			case it.Card.Kind == "ask":
				if len(c.Key) == 1 && c.Key[0] >= '1' && c.Key[0] <= '9' {
					o.key = c.Key
				}
			case c.Key == "⏎":
				o.key = "y"
			case c.Key == "esc":
				o.key = "n"
			case len(c.Key) == 1:
				o.key = c.Key
			}
		case "pause.rework":
			o.key = c.Key
			o.now = c.Key == "t" || c.Key == "d"
		case "requirements.confirm", "change.apply", "change.release", "delivery.show":
			o.key = "y"
		case "change.keep":
			o.key = "n"
		case "architecture.open":
			o.key, o.now = "o", true
		case "open-web.open":
			o.key, o.now = c.Key, true
		}
		if o.key != "" {
			out = append(out, o)
		}
	}
	if ret != nil {
		out = slices.DeleteFunc(out, func(o attentionOption) bool { return o.key == "n" })
		out = append(out, *ret)
	}
	return out
}

// CodexAccountCard is the kind of the card about a used-up Codex account.
const CodexAccountCard = "codex-account"

// CodexAccountRevision binds an answer to one exhaustion and the account on
// offer.
func CodexAccountRevision(card control.CodexCard) string {
	return CodexAccountCard + ":" + string(card.ID) + ":" + string(card.Candidate.Label)
}

// CodexAccountDecision is the question about a used-up Codex account, in the
// words of both surfaces: each other Codex account with its room and reset
// time, and the answers "Switch" and "Wait for reset". accounts are the
// Board's, in their order. Figures move only in Lines and Summary, so a new
// reading does not take a key press or a click from the owner; another
// account on offer is another revision.
func CodexAccountDecision(card control.CodexCard, accounts []vm.AccountRoom, now time.Time) vm.Decision {
	from, to := "the account in use", "the other account"
	var lines []vm.CardLine
	for _, a := range accounts {
		if a.Provider != "codex" {
			continue
		}
		if a.Dispatch {
			from = cmp.Or(a.Label, from)
			continue
		}
		line := vm.CardLine{Label: strings.Join(slices.DeleteFunc([]string{a.Label, a.Plan}, func(s string) bool { return s == "" }), " · "),
			Text: codexRoomText(a, now)}
		if app.CodexAccountRef(a.Account) == card.Candidate.Label {
			to = cmp.Or(a.Label, to)
			if left := card.Candidate.Left; card.Model != "" && left != nil {
				line.Text = fmt.Sprintf("%d%% left for %s · %s", *left, card.Model, line.Text)
			}
			line.Tone = vm.ToneInfo
		}
		lines = append(lines, line)
	}
	spent := "no limit left"
	if left := card.Account.Left; left != nil && *left > 0 {
		spent = fmt.Sprintf("too little limit left to work with (%d%%)", *left)
	}
	if card.Model != "" {
		spent += " for " + card.Model
	}
	d := vm.Decision{
		Kind:     CodexAccountCard,
		Revision: CodexAccountRevision(card),
		Title:    "Switch the Codex account?",
		Summary:  "Codex has " + spent + " on " + from + ".",
		ChangedNote: "Switch: Codex work started from now on uses " + to + ", and work already running keeps its account. " +
			"Wait: Marshal keeps " + from + ". Marshal never switches by itself. " +
			"Until you answer, and while Codex waits, a task in Auto can still go to another provider that has room.",
		Lines:   lines,
		Actions: []vm.Key{{Key: "⏎/y", Label: "Switch to " + to}, {Key: "n", Label: "Wait for reset"}},
	}
	if card.ResetsAt.After(now) {
		d.Summary += " It resets " + codexReset(card.ResetsAt, now) + "."
	}
	return d
}

// codexRoomText is what the last reading says about an account. What it does
// not say is called unknown.
func codexRoomText(a vm.AccountRoom, now time.Time) string {
	var parts []string
	switch {
	case a.State == vm.RoomAvailable:
		parts = append(parts, "has room now")
	case a.State == vm.RoomLimited && a.ReturnsAt.After(now):
		parts = append(parts, "limit reached, back "+codexReset(a.ReturnsAt, now))
	case a.State == vm.RoomLimited:
		parts = append(parts, "limit reached, reset time unknown")
	case a.Stale:
		return "unknown: the last reading is old"
	default:
		parts = append(parts, "unknown: no new reading yet")
	}
	for _, w := range []struct {
		name string
		used int
		at   time.Time
	}{{"5h", a.Used5h, a.Reset5h}, {"weekly", a.UsedWk, a.ResetWk}} {
		if w.used < 0 {
			continue
		}
		text := fmt.Sprintf("%s %d%% used", w.name, w.used)
		if w.at.After(now) {
			text += ", resets " + codexReset(w.at, now)
		}
		parts = append(parts, text)
	}
	if n := a.ResetCredits; n != nil && *n == 1 {
		parts = append(parts, "1 limit reset available")
	} else if n != nil && *n > 1 {
		parts = append(parts, fmt.Sprintf("%d limit resets available", *n))
	}
	return strings.Join(parts, " · ")
}

func codexReset(at, now time.Time) string {
	return app.QuotaResetClock(at, now) + " (in " + vm.Left(at, now) + ")"
}
