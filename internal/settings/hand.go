package settings

import (
	"context"

	"github.com/Zen1th53/marshal/internal/settings/choices"
)

// Hand changes settings for one place, so that the history can name it. Its
// functions are those of Head.
type Hand struct {
	h   *Head
	who string
}

// As returns the hand of a place, in words for the user, for example "Web window".
func (h *Head) As(who string) Hand { return Hand{h, who} }

// do makes one change and tells the watchers.
func (d Hand) do(f func(h *Head) error) error {
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	d.h.who = d.who
	return d.h.change(func() error { return f(d.h) })
}

// Set is Head.Set.
func (d Hand) Set(ctx context.Context, id, optionID string) error {
	if id == arrangement {
		return d.changeLine(func(h *Head, _ []byte) ([]byte, bool) { return h.line.Arrange(optionID) },
			"This arrangement is not there.")
	}
	d.h.mu.Lock()
	asked := d.h.askedNow()
	d.h.mu.Unlock()
	data, err := choices.Chosen(ctx, asked, id, optionID)
	if err != nil {
		return err
	}
	return d.do(func(h *Head) error { return h.box.Keep(id, data) })
}

// SetTestCommand keeps a test command that the user wrote, for this project. An
// empty one leaves it to Marshal again.
func (d Hand) SetTestCommand(command string) error {
	data, err := choices.Command(command)
	if err != nil {
		return err
	}
	return d.do(func(h *Head) error { return h.box.Keep(choices.TestCommand, data) })
}

// ShowInStatusLine is Head.ShowInStatusLine.
func (d Hand) ShowInStatusLine(itemID string, on bool) error {
	return d.changeLine(func(h *Head, data []byte) ([]byte, bool) { return h.line.Show(data, itemID, on) }, noItem)
}

// MoveInStatusLine is Head.MoveInStatusLine.
func (d Hand) MoveInStatusLine(itemID string, earlier bool) error {
	return d.changeLine(func(h *Head, data []byte) ([]byte, bool) { return h.line.Move(data, itemID, earlier) }, noItem)
}

const noItem = "The status line does not have this item."

func (d Hand) changeLine(f func(*Head, []byte) ([]byte, bool), otherwise string) error {
	return d.do(func(h *Head) error {
		data, _, _ := h.box.Value(choices.StatusLine) // Keep refuses when this failed
		data, ok := f(h, data)
		if !ok {
			return &choices.Problem{Sentence: otherwise}
		}
		return h.box.Keep(choices.StatusLine, data)
	})
}

// OnlyHere is Head.OnlyHere.
func (d Hand) OnlyHere(id string, own bool) error {
	return d.do(func(h *Head) error { return h.box.Here(record(id), own) })
}

// Reset is Head.Reset.
func (d Hand) Reset(id string) error {
	return d.do(func(h *Head) error { return h.box.Back(record(id)) })
}

// ResetAll is Head.ResetAll.
func (d Hand) ResetAll() error { return d.do(func(h *Head) error { return h.box.BackAll() }) }
