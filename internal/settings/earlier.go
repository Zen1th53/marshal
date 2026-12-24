package settings

import (
	"context"
	"fmt"
	"slices"

	"github.com/Zen1th53/marshal/internal/settings/choices"
)

// The names of the records that say that the settings of an earlier Marshal were
// looked at. The user and each project have their own. Those of Earlier.More are
// marked apart, because they were not always looked at.
const (
	taken     = "taken-from-earlier"
	takenMore = "taken-from-earlier-more"
)

// Taken is what became of the settings of an earlier Marshal.
type Taken struct {
	Names []string // the titles of the settings that were taken over
	Left  []string // a sentence for the user about each choice that could not be
}

// TakeEarlier takes over what the user had chosen in an earlier Marshal, once, and
// never in place of something that was ever chosen here. It returns the names of
// the settings that were taken. When the engines cannot be asked just now, it
// returns an error and looks at what depends on them again the next time.
func (h *Head) TakeEarlier(ctx context.Context, e Earlier) ([]string, error) {
	t, err := h.TakeOver(ctx, e)
	return t.Names, err
}

// TakeOver is TakeEarlier, and tells also what could not be taken over.
func (h *Head) TakeOver(ctx context.Context, e Earlier) (Taken, error) {
	h.mu.Lock()
	t := taking{ctx: ctx, h: h, box: h.box, asked: h.askedNow()}
	h.mu.Unlock()

	t.part(false, taken, func() error {
		return t.choose(false, choice{choices.CrashReports, e.CrashReports}, choice{choices.OpenWeb, e.OpenWeb}, choice{choices.Appearance, e.Appearance})
	})
	if e.More != nil {
		t.part(false, takenMore, func() error { return t.moreOfUser(*e.More) })
	}
	t.part(true, taken, func() error { return t.start(e.Start) })
	if e.More != nil {
		t.part(true, takenMore, func() error { return t.moreOfProject(*e.More) })
	}
	return t.done, t.problem
}

// taking is one look at what an earlier Marshal left.
type taking struct {
	ctx     context.Context
	h       *Head
	box     *choices.Box // of the project that was open at the start
	asked   choices.Asked
	left    []string // of the part that is looked at now
	done    Taken
	problem error // the first one
}

// choice is an option of a setting, "" when nothing was chosen.
type choice struct{ id, option string }

// otherProject: another one may be opened while the engines are asked.
var otherProject = &choices.Problem{Sentence: "Another project was opened, so its earlier settings are looked at on their own."}

// part looks at one part of the settings, unless its mark says that it was done. What
// could not be taken is told only when the part is done, so that it is told once.
func (t *taking) part(inProject bool, mark string, look func() error) {
	t.left = nil
	done, err := t.marked(inProject, mark)
	if err == nil && !done {
		if err = look(); err == nil {
			err = t.mark(inProject, mark)
		}
		if err == nil {
			t.done.Left = append(t.done.Left, t.left...)
		}
	}
	if t.problem == nil {
		t.problem = err
	}
}

// marked reports whether a part is done. A level without a store is.
func (t *taking) marked(inProject bool, mark string) (bool, error) {
	t.h.mu.Lock()
	defer t.h.mu.Unlock()
	if t.h.box != t.box {
		return true, otherProject
	}
	s := t.h.stores[inProject]
	if s.Get == nil || s.Put == nil {
		return true, nil
	}
	data, err := s.Get(mark)
	if err != nil {
		return true, &choices.Problem{Sentence: "The settings of the earlier Marshal could not be taken over just now.", Cause: err}
	}
	return data != nil, nil
}

func (t *taking) mark(inProject bool, mark string) error {
	t.h.mu.Lock()
	defer t.h.mu.Unlock()
	if t.h.box != t.box {
		return otherProject
	}
	if err := t.h.stores[inProject].Put(mark, []byte(`true`)); err != nil {
		return &choices.Problem{Sentence: "The settings of the earlier Marshal could not all be taken over.", Cause: err}
	}
	return nil
}

// take saves one value, nil when there is none, and reports whether it was taken.
func (t *taking) take(inProject bool, id string, data []byte) (bool, error) {
	if data == nil {
		return false, nil
	}
	var is bool
	err := t.h.As("Earlier Marshal").do(func(h *Head) (err error) {
		if h.box != t.box {
			return otherProject
		}
		is, err = h.box.Take(inProject, id, data)
		return err
	})
	is = is && err == nil
	if is {
		t.done.Names = append(t.done.Names, choices.Title(id))
	}
	return is, err
}

func (t *taking) choose(inProject bool, all ...choice) error {
	for _, c := range all {
		if c.option == "" {
			continue
		}
		data, err := choices.Chosen(t.ctx, t.asked, c.id, c.option)
		if err != nil {
			continue // a choice that is gone
		}
		if _, err := t.take(inProject, c.id, data); err != nil {
			return err
		}
	}
	return nil
}

func (t *taking) start(s Start) error {
	if s.Engine == "" {
		return nil
	}
	data, err := t.asked.Closest(t.ctx, s.Engine, s.Model, s.Effort)
	if err != nil {
		return err
	}
	if data == nil {
		t.left = append(t.left, "The engine that conversations started with in the earlier Marshal is not here now, so it was not taken over.")
		return nil
	}
	is, err := t.take(true, choices.Start, data)
	b := choices.ReadStart(data)
	if lost := choices.Lost(b, s.Model, s.Effort); is && lost != "" {
		t.left = append(t.left, fmt.Sprintf("The %s that conversations started with in the earlier Marshal is not offered by %s now, so the usual one is used.", lost, b.EngineName))
	}
	return err
}

func (t *taking) moreOfUser(m EarlierMore) error {
	err := t.choose(false, choice{choices.Updates, m.Updates}, choice{choices.Movement, m.Movement})
	if err != nil || len(m.Accounts) == 0 {
		return err
	}
	data, left, err := t.asked.EarlierAccounts(t.ctx, m.Accounts)
	t.left = append(t.left, left...)
	if err == nil {
		_, err = t.take(false, choices.Accounts, data)
	}
	return err
}

// moreOfProject takes first what needs no engine.
func (t *taking) moreOfProject(m EarlierMore) error {
	if err := t.choose(true, choice{choices.Memory, m.Memory}, choice{choices.Notices, m.Notices}); err != nil {
		return err
	}
	for _, x := range []struct {
		id string
		n  int
	}{{choices.WorkersAtOnce, m.WorkersAtOnce}, {choices.WorkerMinutes, m.WorkerMinutes}} {
		if _, err := t.take(true, x.id, choices.Number(x.id, x.n)); err != nil {
			return err
		}
	}
	if m.TestCommand {
		t.left = append(t.left, "The earlier Marshal kept only the beginning of the test command, so it was not taken over. Choose the whole one in Settings.")
	}
	if len(m.WorkersOff) > 0 && t.asked.Engines != nil {
		engines, err := t.asked.Engines(t.ctx)
		if err != nil {
			return &choices.Problem{Sentence: "The engines could not be listed just now.", Cause: err}
		}
		for _, e := range engines {
			if slices.Contains(m.WorkersOff, e.ID) {
				t.left = append(t.left, e.Name+" was switched off for workers in the earlier Marshal. Here an engine is switched off for conversations too, so it stayed on. You can switch it off in Settings.")
			}
		}
	}
	if len(m.WorkersOfEngine) > 0 {
		data, err := t.asked.EarlierLimits(t.ctx, m.WorkersOfEngine)
		if err != nil {
			return err
		}
		if _, err := t.take(true, choices.WorkersOfEngine, data); err != nil {
			return err
		}
	}
	chosen := map[string]choices.Beginning{}
	for engine, s := range m.Workers {
		chosen[engine] = choices.Beginning{Model: s.Model, Effort: s.Effort}
	}
	if len(chosen) == 0 {
		return nil
	}
	data, left, err := t.asked.EarlierWorkers(t.ctx, chosen)
	t.left = append(t.left, left...)
	if err == nil {
		_, err = t.take(true, choices.Workers, data)
	}
	return err
}
