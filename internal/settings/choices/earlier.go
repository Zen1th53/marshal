package choices

import (
	"context"
	"maps"
	"net/url"
	"slices"
	"strconv"

	"github.com/Zen1th53/marshal/internal/settings/choices/each"
)

// What was chosen in an earlier Marshal, turned into values for Take. A value is nil
// when nothing is left of the choice; left are sentences about what is not taken. An
// error says that the engines could not be asked just now.

// Number returns the option of a setting that is nearest to a number of then: never
// more workers and never less time than was chosen.
func Number(id string, n int) []byte {
	c, _ := find(id)
	if option := nearest(c.options, n, id == WorkerMinutes); option != "" {
		return write(option)
	}
	return nil
}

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

// EarlierLimits is how many workers each engine may have.
func (a Asked) EarlierLimits(ctx context.Context, most map[string]int) (data []byte, err error) {
	engines, note := a.listed(ctx)
	if note != "" {
		return nil, refuse(note)
	}
	for _, row := range limitRows(engines) {
		var options []Option
		for _, o := range row.Options {
			options = append(options, Option{ID: o.ID})
		}
		if value := nearest(options, most[row.Engine], false); value != "" {
			data = add(data, WorkersOfEngine, row, value)
		}
	}
	return data, nil
}

// EarlierAccounts is the account of each engine, by its ID.
func (a Asked) EarlierAccounts(ctx context.Context, chosen map[string]string) (data []byte, left []string, err error) {
	engines, note := a.listed(ctx)
	if note != "" {
		return nil, nil, refuse(note)
	}
	all, note := a.accounts(ctx)
	if note != "" {
		return nil, nil, refuse(note)
	}
	rows := everyAccount(engines, all)
	for _, e := range engines {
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
	h := Helpers{Of: map[string]Beginning{}}
	for _, engine := range slices.Sorted(maps.Keys(chosen)) {
		c := chosen[engine]
		if c.Model == "" && c.Effort == "" {
			continue
		}
		found, err := a.Closest(ctx, engine, c.Model, c.Effort)
		if err != nil {
			return nil, nil, err
		}
		if found == nil {
			continue // an engine that is not here has no workers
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
