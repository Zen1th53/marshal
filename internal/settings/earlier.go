package settings

import (
	"context"

	"github.com/Zen1th53/marshal/internal/settings/choices"
)

// taken is the name of the record that says that the settings of an earlier
// Marshal were looked at. The user and each project have their own.
const taken = "taken-from-earlier"

// TakeEarlier takes over what the user had chosen in an earlier Marshal, once, and
// never in place of something that was ever chosen here. It returns the names of
// the settings that were taken. When the engines cannot be asked just now, it
// returns an error and looks at the start of a conversation again the next time.
func (h *Head) TakeEarlier(ctx context.Context, e Earlier) ([]string, error) {
	h.mu.Lock()
	user, err := h.wasTaken(false)
	project, projectErr := h.wasTaken(true)
	asked, box := h.askedNow(), h.box
	h.mu.Unlock()

	hand := h.As("Earlier Marshal")
	var names []string
	// Another project may have been opened while the engines were asked.
	other := &choices.Problem{Sentence: "Another project was opened, so its earlier settings are looked at on their own."}
	take := func(inProject bool, id string, data []byte) error {
		return hand.do(func(h *Head) error {
			if h.box != box {
				return other
			}
			is, err := h.box.Take(inProject, id, data)
			if is && err == nil {
				names = append(names, choices.Title(id))
			}
			return err
		})
	}
	mark := func(inProject bool) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.box != box {
			return other
		}
		if err := h.stores[inProject].Put(taken, []byte(`true`)); err != nil {
			return &choices.Problem{Sentence: "The settings of the earlier Marshal could not all be taken over.", Cause: err}
		}
		return nil
	}

	if err != nil {
		return nil, err
	}
	if !user {
		for _, one := range [][2]string{{choices.CrashReports, e.CrashReports}, {choices.OpenWeb, e.OpenWeb}, {choices.Appearance, e.Appearance}} {
			if one[1] == "" {
				continue
			}
			data, err := choices.Chosen(ctx, asked, one[0], one[1])
			if err != nil {
				continue // a choice that is gone
			}
			if err := take(false, one[0], data); err != nil {
				return names, err
			}
		}
		if err := mark(false); err != nil {
			return names, err
		}
	}

	if projectErr != nil || project {
		return names, projectErr
	}
	if e.Start.Engine != "" {
		data, err := asked.Closest(ctx, e.Start.Engine, e.Start.Model, e.Start.Effort)
		if err != nil {
			return names, err
		}
		if data != nil {
			if err := take(true, choices.Start, data); err != nil {
				return names, err
			}
		}
	}
	return names, mark(true)
}

// wasTaken reports whether this level is done. A level without a store is.
func (h *Head) wasTaken(inProject bool) (bool, error) {
	s := h.stores[inProject]
	if s.Get == nil || s.Put == nil {
		return true, nil
	}
	data, err := s.Get(taken)
	if err != nil {
		return true, &choices.Problem{Sentence: "The settings of the earlier Marshal could not be taken over just now.", Cause: err}
	}
	return data != nil, nil
}
