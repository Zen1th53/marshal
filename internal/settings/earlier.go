package settings

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/settings/choices"
)

// The names of the records that say that the settings of an earlier Marshal were
// looked at. The user and each project have their own. Earlier.More and Earlier.Heat
// are marked apart, because they may be given only after the rest was taken, and so
// are the models for workers, because an engine must answer for them.
const (
	taken        = "taken-from-earlier"
	takenMore    = "taken-from-earlier-more"
	takenWorkers = "taken-from-earlier-workers"
	takenHeat    = "taken-from-earlier-heat"
)

// Taken is what became of the settings of an earlier Marshal.
type Taken struct {
	values []string // what was taken, each with its value in words
	hints  []string // sentences about what was taken but means more here
	left   []string // a sentence about each choice that could not be taken
}

// Sentences are all that the user is to be told, once: first what was taken over, in
// one sentence with the values, then what could not be. There are none when there was
// nothing.
func (t Taken) Sentences() []string {
	var all []string
	if len(t.values) > 0 {
		all = append(all, "Taken over from the earlier Marshal: "+strings.Join(t.values, "; ")+". You can change it in Settings.")
	}
	return append(append(all, t.hints...), t.left...)
}

// TakeOver takes over what the user had chosen in an earlier Marshal, once, and
// never in place of something that was ever chosen here. When the engines cannot be
// asked just now, it returns an error and looks at what depends on them again the
// next time.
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
	if e.Heat != nil {
		t.part(false, takenHeat, func() error { return t.heat(*e.Heat) })
	}
	whole := func(look func() error) func() error {
		return func() error {
			if err := look(); err != nil || e.More == nil || !e.More.Unread {
				return err
			}
			return &choices.Problem{Sentence: "Some settings of the earlier Marshal could not be read, so they are looked at again at the next start."}
		}
	}
	t.part(true, taken, whole(func() error { return t.start(e.Start) }))
	if e.More != nil {
		t.part(true, takenMore, whole(func() error { return t.moreOfProject(*e.More, e.Start.Engine) }))
		t.part(true, takenWorkers, whole(func() error { return t.workers(*e.More) }))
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
			t.done.left = append(t.done.left, t.left...)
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
	if data != nil && !bytes.Equal(data, []byte("true")) {
		return true, &choices.Problem{Sentence: "Marshal cannot tell whether the earlier settings were already taken over."}
	}
	return data != nil, nil
}

func (t *taking) mark(inProject bool, mark string) error {
	return t.h.As("").do(func(h *Head) error {
		if h.box != t.box {
			return otherProject
		}
		store := h.stores[inProject]
		if data, err := store.Get(mark); err != nil || data != nil && !bytes.Equal(data, []byte("true")) {
			return &choices.Problem{Sentence: "Marshal could not check whether the earlier settings were taken over.", Cause: err}
		}
		if err := store.Put(mark, []byte("true")); err != nil {
			return &choices.Problem{Sentence: "Marshal could not record that the earlier settings were taken over.", Cause: err}
		}
		return nil
	})
}

// take saves one value, nil when there is none, and reports whether it was taken. was
// is what was chosen then, in words, when the value is not quite that.
func (t *taking) take(inProject bool, id string, data []byte, was string) (bool, error) {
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
		words := t.box.Say(id, data)
		if id == choices.Workers {
			words = choices.WordsOfWorkers(data)
		}
		if was != "" {
			words += ", in place of " + was
		}
		t.done.values = append(t.done.values, choices.Title(id)+" ("+words+")")
	}
	return is, err
}

// fresh reports whether nothing was ever chosen here, so that nobody is told of an old
// choice that would not count anyway.
func (t *taking) fresh(inProject bool, id string) (bool, error) {
	t.h.mu.Lock()
	defer t.h.mu.Unlock()
	if t.h.box != t.box {
		return false, otherProject
	}
	return t.box.Fresh(inProject, id)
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
		if _, err := t.take(inProject, c.id, data, ""); err != nil {
			return err
		}
	}
	return nil
}

func (t *taking) start(s Start) error {
	if s.Engine == "" {
		return nil
	}
	if fresh, err := t.fresh(true, choices.Start); !fresh {
		return err
	}
	data, err := t.asked.Closest(t.ctx, s.Engine, s.Model, s.Effort)
	if err != nil {
		return err
	}
	if data == nil {
		t.leave("The engine that conversations started with in the earlier Marshal is not here now, so it was not taken over.")
		return nil
	}
	is, err := t.take(true, choices.Start, data, "")
	b := choices.ReadStart(data)
	if lost := choices.Lost(b, s.Model, s.Effort); is && lost != "" && s.Model == "" {
		t.leave(choices.EffortAlone(s.Effort, "for conversations with "+b.EngineName))
	} else if is && lost != "" {
		t.leave(fmt.Sprintf("The %s that conversations started with in the earlier Marshal is not offered by %s now, so the usual one is used.", lost, b.EngineName))
	}
	return err
}

func (t *taking) moreOfUser(m EarlierMore) error {
	if err := t.choose(false, choice{choices.Updates, m.Updates}, choice{choices.Movement, m.Movement}); err != nil {
		return err
	}
	t.gone(m.GoneOfUser)
	fresh, err := t.fresh(false, choices.Accounts)
	if !fresh || len(m.Accounts) == 0 {
		return err
	}
	data, left, err := t.asked.EarlierAccounts(t.ctx, m.Accounts)
	t.leave(left...)
	if err == nil {
		_, err = t.take(false, choices.Accounts, data, "")
	}
	return err
}

func (t *taking) heat(old Heat) error {
	fresh, err := t.fresh(false, choices.Heat)
	if !fresh {
		return err
	}
	degrees := t.asked.Degrees != nil && t.asked.Degrees()
	data, lost := choices.EarlierHeat(old.Off, old.From, old.Until, int(old.Over.Seconds()), degrees)
	if lost {
		t.leave("This computer does not tell its temperature in degrees, so the temperatures that you chose for a hot computer in the earlier Marshal were not taken over.")
	}
	_, err = t.take(false, choices.Heat, data, "")
	return err
}

// leave adds sentences about what is not taken.
func (t *taking) leave(sentences ...string) { t.left = append(t.left, sentences...) }

// gone tells of choices that have no counterpart here.
func (t *taking) gone(names []string) {
	if len(names) > 0 {
		t.leave("These choices from the earlier Marshal have no counterpart here, so they were not taken over: " + strings.Join(names, "; ") + ".")
	}
}

// moreOfProject takes first what needs no engine. start is the engine that
// conversations started with then.
func (t *taking) moreOfProject(m EarlierMore, start string) error {
	if err := t.choose(true, choice{choices.Memory, m.Memory}, choice{choices.Notices, m.Notices}); err != nil {
		return err
	}
	silence := 0
	if m.WorkerSilence.Chosen {
		silence = m.WorkerSilence.Most
	}
	for _, x := range []struct {
		id string
		n  int
	}{{choices.WorkersAtOnce, m.WorkersAtOnce}, {choices.WorkerMinutes, m.WorkerMinutes}, {choices.WorkerSilence, silence}} {
		data, was := choices.Number(x.id, x.n)
		if x.id == choices.WorkerSilence && m.WorkerSilence == (Limit{Chosen: true}) {
			data = choices.Never()
		}
		if _, err := t.take(true, x.id, data, was); err != nil {
			return err
		}
	}
	t.gone(m.Gone)
	if m.TestCommand {
		fresh, err := t.fresh(true, choices.TestCommand)
		if err != nil {
			return err
		}
		if fresh {
			t.leave("The earlier Marshal kept only the beginning of the test command, so it was not taken over. Choose the whole one in Settings.")
		}
	}
	if err := t.enginesOff(m, start); err != nil {
		return err
	}
	if len(m.WorkersOfEngine) > 0 {
		data, was, err := t.asked.EarlierLimits(t.ctx, m.WorkersOfEngine)
		if err != nil {
			return err
		}
		if _, err := t.take(true, choices.WorkersOfEngine, data, was); err != nil {
			return err
		}
	}
	of := slices.Clone(m.WorkersOff)
	for engine, n := range m.WorkersOfEngine {
		if n > 0 {
			of = append(of, engine)
		}
	}
	of = slices.AppendSeq(of, maps.Keys(m.Workers))
	if len(of) == 0 {
		return nil
	}
	left, err := t.asked.EarlierUnknown(t.ctx, of)
	t.leave(left...)
	return err
}

// enginesOff switches off here what was off for workers, but nothing that
// conversations started with, then or now.
func (t *taking) enginesOff(m EarlierMore, start string) error {
	fresh, err := t.fresh(true, choices.Engines)
	if !fresh || len(m.WorkersOff) == 0 {
		return err
	}
	t.h.mu.Lock()
	now, _, _ := t.box.Value(choices.Start)
	t.h.mu.Unlock()
	data, names, left, err := t.asked.EarlierOff(t.ctx, m.WorkersOff, []string{m.Leads, start, choices.ReadStart(now).Engine})
	if err != nil {
		return err
	}
	t.leave(left...)
	is, err := t.take(true, choices.Engines, data, "")
	if is {
		t.done.hints = append(t.done.hints, "Off only for workers in the earlier Marshal: "+strings.Join(names, ", ")+". Here that counts for conversations too; you can switch it on again in Settings.")
	}
	return err
}

func (t *taking) workers(m EarlierMore) error {
	fresh, err := t.fresh(true, choices.Workers)
	if !fresh || len(m.Workers) == 0 {
		return err
	}
	chosen := map[string]choices.Beginning{}
	for engine, s := range m.Workers {
		chosen[engine] = choices.Beginning{Model: s.Model, Effort: s.Effort}
	}
	data, left, err := t.asked.EarlierWorkers(t.ctx, chosen)
	t.leave(left...)
	if err == nil {
		_, err = t.take(true, choices.Workers, data, "")
	}
	return err
}
