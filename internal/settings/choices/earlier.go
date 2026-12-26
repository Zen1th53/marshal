package choices

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/settings/choices/each"
)

// What was chosen in an earlier Marshal, turned into values for Take. A value is nil
// when nothing is left of the choice; left are sentences about what is not taken. An
// error says that the engines could not be asked just now.

// Number returns the option of a setting that is nearest to a number of then: never
// more workers, never less time to work and never a later word about a silent worker.
// was is the number of then in words, when the option is another one.
func Number(id string, n int) (data []byte, was string) {
	c, _ := find(id)
	option := nearest(c.options, n, id == WorkerMinutes)
	if option == "" {
		return nil, ""
	}
	if option != strconv.Itoa(n) {
		was = strconv.Itoa(n)
		if id != WorkersAtOnce {
			was += " minutes"
		}
	}
	return write(option), was
}

// Never is the option of WorkerSilence that tells nothing.
func Never() []byte { return write("0") }

// nearest looks among the options that are numbers above 0, which stand in order. It
// returns "" when n is no choice.
func nearest(options []Option, n int, orMore bool) string {
	if n <= 0 {
		return ""
	}
	found := ""
	for _, o := range options {
		has, err := strconv.Atoi(o.ID)
		if err != nil || has == 0 { // the usual one, or no limit
			continue
		}
		if has > n && found != "" && !orMore {
			break
		}
		found = o.ID
		if has >= n {
			break
		}
	}
	return found
}

// known are the engines that are here, and with them those that are not installed.
func (a Asked) known(ctx context.Context) (here, all []Named, err error) {
	here, note := a.listed(ctx)
	if note != "" {
		return nil, nil, refuse(note)
	}
	all = slices.Clone(here)
	if a.Known != nil {
		for _, e := range a.Known() {
			if _, there := name(all, e.ID); !there {
				all = append(all, e)
			}
		}
	}
	return here, all, nil
}

// EarlierUnknown says which of these engines this Marshal does not work with at all.
func (a Asked) EarlierUnknown(ctx context.Context, engines []string) (left []string, err error) {
	_, all, err := a.known(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range slices.Compact(slices.Sorted(slices.Values(engines))) {
		if _, there := name(all, id); there {
			continue
		}
		called := "an engine that you had there"
		if id == "opencode" {
			called = "OpenCode"
		}
		left = append(left, "This Marshal does not work with "+called+", so what you chose for it in the earlier Marshal was not taken over.")
	}
	return left, nil
}

// EarlierOff switches off the engines that were off for workers, but none of those
// that lead a conversation, and never all that are here. names are the ones that are
// off now.
func (a Asked) EarlierOff(ctx context.Context, off, leading []string) (data []byte, names, left []string, err error) {
	here, all, err := a.known(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	const stays = " was switched off for workers in the earlier Marshal. Here an engine is switched off for conversations too, and "
	is := func(e Named) bool { return slices.Contains(off, e.ID) && !slices.Contains(leading, e.ID) }
	oneStays := slices.ContainsFunc(here, func(e Named) bool { return !is(e) })
	for _, e := range all {
		_, installed := name(here, e.ID)
		switch {
		case !slices.Contains(off, e.ID):
		case !is(e):
			left = append(left, e.Name+stays+"your conversations use it, so it stayed on.")
		case installed && !oneStays:
			left = append(left, e.Name+stays+"one engine must stay on, so it stayed on.")
		default:
			data = add(data, Engines, onOffRows([]Named{e})[0], "off")
			names = append(names, e.Name)
		}
	}
	return data, names, left, nil
}

// EarlierLimits is how many workers each engine may have. was names the numbers of
// then that became another one.
func (a Asked) EarlierLimits(ctx context.Context, most map[string]int) (data []byte, was string, err error) {
	_, all, err := a.known(ctx)
	if err != nil {
		return nil, "", err
	}
	var others []string
	for _, row := range limitRows(all) {
		var options []Option
		for _, o := range row.Options {
			options = append(options, Option{ID: o.ID})
		}
		n := most[row.Engine]
		value := nearest(options, n, false)
		if value == "" {
			continue
		}
		data = add(data, WorkersOfEngine, row, value)
		if value != strconv.Itoa(n) {
			others = append(others, fmt.Sprintf("%s: %d", row.Name, n))
		}
	}
	return data, strings.Join(others, " · "), nil
}

// EarlierAccounts is the account of each engine, by its ID.
func (a Asked) EarlierAccounts(ctx context.Context, chosen map[string]string) (data []byte, left []string, err error) {
	here, known, err := a.known(ctx)
	if err != nil {
		return nil, nil, err
	}
	all, note := a.accounts(ctx)
	if note != "" {
		return nil, nil, refuse(note)
	}
	rows := everyAccount(here, all)
	for _, e := range known {
		account := chosen[e.ID]
		if account == "" {
			continue
		}
		i := slices.IndexFunc(rows, func(r each.Row) bool {
			return r.Engine == e.ID && slices.ContainsFunc(r.Options, func(o each.Option) bool { return o.ID == account })
		})
		if i < 0 {
			left = append(left, "The account of "+e.Name+" that you chose in the earlier Marshal is not here now, so it was not taken over.")
			continue
		}
		if account != rows[i].Usual {
			data = add(data, Accounts, rows[i], account)
		}
	}
	return data, left, nil
}

// add puts what is chosen in a row among the choices of the other engines.
func add(data []byte, id string, row each.Row, option string) []byte {
	one, _, _, _ := each.Pick(id, id+"/"+url.PathEscape(row.Engine)+"/"+url.PathEscape(option), []each.Row{row})
	return each.Merge(data, one)
}

// EarlierWorkers is the model and effort for the workers of each engine.
func (a Asked) EarlierWorkers(ctx context.Context, chosen map[string]Beginning) (data []byte, left []string, err error) {
	here, all, err := a.known(ctx)
	if err != nil {
		return nil, nil, err
	}
	h := Helpers{Of: map[string]Beginning{}}
	for _, engine := range slices.Sorted(maps.Keys(chosen)) {
		c := chosen[engine]
		called, known := name(all, engine)
		if !known || c.Model == "" && c.Effort == "" {
			continue // EarlierUnknown tells of an unknown one
		}
		if c.Model == "" {
			left = append(left, EffortAlone(c.Effort, "for workers of "+called))
			continue
		}
		if _, installed := name(here, engine); !installed {
			left = append(left, called+" is not installed here, so the model for its workers from the earlier Marshal was not taken over.")
			continue
		}
		found, err := a.Closest(ctx, engine, c.Model, c.Effort)
		if err != nil {
			return nil, nil, err
		}
		if found == nil {
			continue // it went away meanwhile
		}
		b := ReadStart(found)
		if b.Model != "" {
			h.Of[engine] = b
		}
		if lost := Lost(b, c.Model, c.Effort); lost != "" {
			left = append(left, "The "+lost+" for workers of "+b.EngineName+" from the earlier Marshal is not offered now, so it was not taken over.")
		}
	}
	if len(h.Of) == 0 {
		return nil, left, nil
	}
	return write(h), left, nil
}

// EffortAlone says why an effort without a model is not taken: not every model has
// it, and an engine does not begin with one that its model lacks.
func EffortAlone(effort, forWhat string) string {
	return "The effort “" + effort + "” " + forWhat + " was chosen without a model in the earlier Marshal. Here an effort belongs to a model, so it was not taken over; choose both in Settings."
}

// WordsOfWorkers says what was taken for the workers of each engine.
func WordsOfWorkers(data []byte) string {
	var words []string
	of := ReadWorkers(data).Of
	for _, engine := range slices.Sorted(maps.Keys(of)) {
		words = append(words, of[engine].words())
	}
	return strings.Join(words, "; ")
}

// Lost names what Closest had to leave out: "model", "effort" or nothing.
func Lost(b Beginning, model, effort string) string {
	switch {
	case b.Model != model:
		return "model"
	case b.Effort != effort:
		return "effort"
	}
	return ""
}
