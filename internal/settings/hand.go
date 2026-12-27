package settings

import (
	"context"
	"maps"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/settings/choices"
	"github.com/Zen1th53/marshal/internal/settings/statusline"
)

// Hand changes settings for one place, so that the history can name it.
type Hand struct {
	h   *Head
	who string
}

// As returns the hand of a place, in words for the user, for example "Web window".
func (h *Head) As(who string) Hand { return Hand{h, who} }

var localWrites sync.Mutex

// do makes one change and tells the watchers.
func (d Hand) do(f func(h *Head) error) error {
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	if lock := d.h.lockEngines; lock != nil {
		unlock, err := lock()
		if err != nil {
			return &choices.Problem{Sentence: "The settings could not be locked, so nothing was changed.", Cause: err}
		}
		defer unlock()
	} else {
		localWrites.Lock()
		defer localWrites.Unlock()
	}
	d.h.who = d.who
	return d.h.change(func() error { return f(d.h) })
}

// Set keeps the clicked option of a setting. When this project has its own value
// that one is changed, else the user's. What is chosen for one engine changes only
// that engine's.
func (d Hand) Set(ctx context.Context, id, optionID string) error {
	if strings.HasPrefix(optionID, choices.ReplacePrefix) {
		return d.do(func(h *Head) error { return h.box.Replace(id, optionID) })
	}
	if id == arrangement {
		return d.changeLine(func([]byte) ([]byte, bool) { return statusline.Arrange(optionID) },
			"This arrangement is not there.")
	}
	d.h.mu.Lock()
	if id == choices.Engines {
		asked, box := d.h.asked, d.h.box
		d.h.mu.Unlock()
		apply, err := asked.EngineChange(ctx, optionID)
		if err != nil {
			return err
		}
		return d.do(func(h *Head) error {
			if h.box != box {
				return &choices.Problem{Sentence: "The project changed. Please choose again."}
			}
			return apply(h.box)
		})
	}
	asked, box := d.h.askedNow(), d.h.box
	before, level, readErr := box.Value(id)
	d.h.mu.Unlock()
	if readErr != nil {
		return readErr
	}
	data, err := choices.Chosen(ctx, asked, id, optionID)
	if err != nil {
		return err
	}
	return d.do(func(h *Head) error {
		if h.box != box {
			return &choices.Problem{Sentence: "The project changed. Please choose again."}
		}
		if id == choices.Start || id == choices.Workers || id == choices.Permissions {
			engines, _, err := box.Value(choices.Engines)
			if err != nil {
				return err
			}
			if !maps.Equal(asked.Off, choices.ReadOff(engines)) {
				return &choices.Problem{Sentence: "The available engines changed. Please choose again."}
			}
		}
		return box.KeepAfter(id, data, before, level)
	})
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

// ShowInStatusLine turns an item of the status line on or off.
func (d Hand) ShowInStatusLine(itemID string, on bool) error {
	return d.changeLine(func(data []byte) ([]byte, bool) { return statusline.Show(data, itemID, on) }, noItem)
}

// MoveInStatusLine moves an item of the status line one place.
func (d Hand) MoveInStatusLine(itemID string, earlier bool) error {
	return d.changeLine(func(data []byte) ([]byte, bool) { return statusline.Move(data, itemID, earlier) }, noItem)
}

const noItem = "The status line does not have this item."

func (d Hand) changeLine(f func([]byte) ([]byte, bool), otherwise string) error {
	return d.do(func(h *Head) error {
		data, _, err := h.box.Value(choices.StatusLine)
		if err != nil {
			return err
		}
		data, ok := f(data)
		if !ok {
			return &choices.Problem{Sentence: otherwise}
		}
		return h.box.Keep(choices.StatusLine, data)
	})
}

// OnlyHere gives this project its own value of a setting, at first the present
// one; with own false the user's value counts here again.
func (d Hand) OnlyHere(id string, own bool) error {
	return d.do(func(h *Head) error { return h.box.Here(record(id), own) })
}

// Reset puts one setting back to its default. When this project has its own
// value, only that one is changed.
func (d Hand) Reset(id string) error {
	return d.do(func(h *Head) error { return h.box.Back(record(id)) })
}

// ResetAll puts every setting back to its default, the user's and this project's.
func (d Hand) ResetAll() error {
	return d.do(func(h *Head) error { return h.box.BackAll() })
}
