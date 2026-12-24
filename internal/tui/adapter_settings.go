package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// The rows of the ACP adapters in the settings: the switch and the update
// policy of each, and the version in use with what can be done about it. Every
// value is chosen from a list.

const (
	adapterVersionRow = "-adapter-version" // after the provider

	adapterDownload = "Download"
	adapterUpdate   = "Update now"
	adapterRemove   = "Remove"
)

// adapterVersionProvider is the provider of a version row, or "".
func adapterVersionProvider(key string) string {
	provider, ok := strings.CutSuffix(key, adapterVersionRow)
	if !ok || !slices.Contains(settingscatalog.AdapterKeys(), provider+"-adapter") {
		return ""
	}
	return provider
}

// adapterStatusAge is how old the reading of the disk may be: the rows are made
// for every frame of the Web Board.
const adapterStatusAge = 3 * time.Second

var readAdapterStatuses = app.AdapterStatuses

type adapterStatusCache struct {
	mu   sync.Mutex
	at   time.Time
	rows []app.AdapterStatus
}

func (c *adapterStatusCache) read(now time.Time) []app.AdapterStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || now.Sub(c.at) >= adapterStatusAge {
		c.at, c.rows = now, readAdapterStatuses()
	}
	return slices.Clone(c.rows)
}

func (c *adapterStatusCache) forget() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

// addAdapterRows puts the version of each adapter below its settings.
func (w *Workspace) addAdapterRows(view *settingscatalog.Snapshot) {
	for _, s := range w.adapterStatus.read(time.Now()) {
		row := settingscatalog.Row{Key: s.Provider + adapterVersionRow, Scope: "user", Source: "Marshal's adapter folder", Applies: settingscatalog.AdapterApplies,
			OwnerOnly: true, Help: "Which version of the " + s.Name + " adapter Marshal has installed."}
		if row.Value = "not installed"; s.Installed != "" {
			row.Value = s.Installed
			if s.Runner != "" {
				row.Value += " on " + s.Runner
			}
			if s.Next != "" && s.Next != s.Installed {
				row.Help += " New conversations take " + s.Next + "."
			}
		}
		row.Effective, row.Next = row.Value, row.Value
		at := slices.IndexFunc(view.Rows, func(r settingscatalog.Row) bool { return r.Key == s.Provider+"-adapter-updates" })
		if at < 0 {
			at = len(view.Rows) - 1
		}
		view.Rows = slices.Insert(view.Rows, at+1, row)
	}
}

// adapterActions are the clicks that a version row offers.
func adapterActions(installed bool) []string {
	if !installed {
		return []string{adapterDownload}
	}
	return []string{adapterUpdate, adapterRemove}
}

// adapterChoices are the values or actions of a row, nil for every other row.
func (w *Workspace) adapterChoices(key string) []string {
	provider := adapterVersionProvider(key)
	if provider == "" {
		return settingscatalog.AdapterValues(key)
	}
	for _, s := range w.adapterStatus.read(time.Now()) {
		if s.Provider == provider {
			return adapterActions(s.Installed != "")
		}
	}
	return nil
}

var errAdapterElsewhere = plainSentence("Marshal is not running in the background here, so nothing was done.", nil)

// actOnAdapter does one of those actions. The host has the adapters.
func (w *Workspace) actOnAdapter(ctx context.Context, provider, action string) (string, error) {
	if !slices.Contains([]string{adapterDownload, adapterUpdate, adapterRemove}, action) || adapterVersionProvider(provider+adapterVersionRow) == "" {
		return "", errors.New("this adapter has no such action")
	}
	defer w.adapterStatus.forget()
	if w.followsHost() {
		return w.askHost(ctx, string(hostCardName), hostCommand{Source: commandSourceBoard, Card: &hostCardPress{Kind: pressAdapter, Key: provider, Choice: action}})
	}
	desk := hostAdapterDesk()
	if desk == nil {
		return "", errAdapterElsewhere
	}
	if action == adapterRemove {
		// Another Marshal can be at work in the same folder.
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return desk.Remove(ctx, provider)
	}
	if err := desk.CanFetch(ctx, provider); err != nil {
		return "", fmt.Errorf("%w, so nothing was downloaded", err)
	}
	if err := desk.Fetch(provider); err != nil {
		return "", err
	}
	return "Marshal is getting the " + marshalDisplayName(provider) + " adapter. A card shows the progress.", nil
}

var adapterList = paletteList{title: "ACP ADAPTER", hint: "Enter or a click chooses", empty: "no such choice", columns: true}

var adapterChoiceWords = map[string]string{
	"on":                                   "Conversations run over the ACP adapter.",
	"off":                                  "Conversations use Marshal's own connection.",
	settingscatalog.AdapterUpdatesRegistry: "Follow the ACP registry and take newer versions.",
	settingscatalog.AdapterUpdatesTested:   "Stay on the version tested with this Marshal.",
	adapterDownload:                        "Download the adapter into Marshal's own folder.",
	adapterUpdate:                          "Look in the ACP registry now, and install a newer version.",
	adapterRemove:                          "Delete the installed versions.",
}

// adapterSettingRow makes the row open its choices instead of writing a command.
func adapterSettingRow(r settingscatalog.Row, row PaletteAction) PaletteAction {
	provider := adapterVersionProvider(r.Key)
	if provider == "" && settingscatalog.AdapterValues(r.Key) == nil {
		return row
	}
	row.Command, row.Disabled = "", false
	row.cells.detail = append(row.cells.detail, "Enter or a click shows the choices.")
	row.Run = func(w *Workspace, _ context.Context) {
		var rows []PaletteAction
		for _, choice := range w.adapterChoices(r.Key) {
			c := listCells{name: choice, text: adapterChoiceWords[choice]}
			if choice == r.Value {
				c.value = "now"
			}
			rows = append(rows, PaletteAction{ID: "settings/" + r.Key + "/" + choice, Title: choice, Description: c.text, cells: &c,
				Run: func(w *Workspace, ctx context.Context) { w.chooseForAdapter(ctx, r.Key, provider, choice) }})
		}
		w.palette.OpenList(adapterList, rows)
		w.syncMouseMode()
		w.requestRepaint()
	}
	return row
}

func (w *Workspace) chooseForAdapter(ctx context.Context, key, provider, choice string) {
	if provider == "" {
		w.runCommand(ctx, "/marshal settings "+key+" "+choice)
		return
	}
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		text, err := w.actOnAdapter(ctx, provider, choice)
		if err != nil {
			w.memoryAnswer(plainCommandError("That", err), true)
			return
		}
		w.memoryAnswer(text, false)
	})
}
