package install

import "context"

// Counting gives both windows the same question until either answers.
type Counting struct {
	Question, Yes, No string
	Enabled           bool
}

// CountChoice returns the saved permission and any unanswered question.
func (h *Head) CountChoice() Counting {
	ask, enabled := h.counter.Choice()
	if !ask {
		return Counting{Enabled: enabled}
	}
	return Counting{
		Question: "Include this installation in anonymous usage counts? " +
			"At startup, at most once a day, Marshal sends a random installation ID, Marshal version, operating system, processor type and a start marker. " +
			"Registration also sends a locally generated public key. Nothing about projects, code, prompts or files is sent. " +
			"You can switch this off in Settings, which sends an opt-out marker instead of a start marker.",
		Yes: "Yes", No: "No",
	}
}

// SetCount remembers a card answer or a change in Settings.
func (h *Head) SetCount(ctx context.Context, yes bool) error {
	if err := h.counter.Set(ctx, yes); err != nil {
		return err
	}
	h.bell.Ring()
	return nil
}

// StartCount runs once at startup and after a startup Yes.
func (h *Head) StartCount(ctx context.Context) { h.counter.Start(ctx) }

// CountPreview returns the exact request bodies for the next eligible start.
// Registration is empty once the server knows this installation.
func (h *Head) CountPreview() (registration, event string) { return h.counter.Preview() }
