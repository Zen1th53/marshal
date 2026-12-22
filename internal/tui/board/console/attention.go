package console

import (
	"slices"
	"time"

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
	request    *model.InboxItem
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
}

// Attention lives on the terminal event loop, one instance per session.
type Attention struct {
	items                     []AttentionItem
	index                     int
	keys, shown, diff         bool
	file, offset, page, limit int
	painted                   []attentionOption
	diffRows                  []threadRow
	diffWidth                 int
	choice                    vm.Choice
	input                     inbox.View
	feedback                  string
	sent                      map[AttentionID]bool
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

func (a *Attention) cancel() {
	a.choice = vm.Choice{}
	a.input = inbox.View{}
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
	wasSent := a.sent[old.ID()]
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
	if i < 0 || !had {
		a.selectItem(min(a.index, max(0, len(a.items)-1)))
		if had && !wasSent && old.Card.Revision != "" && !old.Card.AnswerPending {
			a.feedback = "Request changed or closed."
		}
	} else {
		a.index = i
		cur := a.current()
		changedRequest := (old.request == nil) != (cur.request == nil) ||
			old.request != nil && cur.request != nil && old.request.Request != cur.request.Request
		if changedRequest || old.Card.Title != cur.Card.Title || !slices.Equal(old.Files, cur.Files) || !slices.Equal(old.Card.Choices, cur.Card.Choices) || old.Card.AnswerPending != cur.Card.AnswerPending {
			a.selectItem(i)
		}
	}
	if keys != a.keys {
		a.shown = false
		a.cancel()
	}
	if a.choice.ID != "" && !a.available(a.choice) {
		a.cancel()
	}
	a.keys = keys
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
				ret = &attentionOption{"n", c, 'r'}
			case c.Value == "allow":
				o.key, o.action = "y", 'a'
			case c.Value == "deny":
				o.key, o.action = "n", 'd'
			}
		case "old-workers.remove", "old-workers.keep", "old-workers.list":
			o.key = c.Key
		case "card.choose":
			if it.Card.Kind == "ask" && len(c.Key) == 1 && c.Key[0] >= '1' && c.Key[0] <= '9' {
				o.key = c.Key
			}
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
