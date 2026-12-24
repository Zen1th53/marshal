package tui

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// A free-form field accepts only a value. Never interpret it as a command.
func (w *Workspace) openSettingValues(ctx context.Context, r settingscatalog.Row, name string) {
	w.settingValues(ctx, r, name, false)
}

// settingValues is openSettingValues. back shows the list of the settings again
// once a value is saved.
func (w *Workspace) settingValues(ctx context.Context, r settingscatalog.Row, name string, back bool) {
	saved := func(ctx context.Context, reply string, err error) {
		if !back {
			return
		}
		if err != nil {
			reply = "Not saved: " + plainCommandError("That", err)
		}
		w.settingsAgain(ctx, r.Key, reply)
	}
	list := paletteList{title: name + " · " + r.Applies, hint: "Click or Enter to save", empty: "no matching value"}
	var rows []PaletteAction
	if key := rowPinKey(r.Key); len(pinnedKeys(pinRow(key))) > 0 && !strings.Contains(r.Source, "pinned:") {
		rows = append(rows, PaletteAction{ID: "keep", Title: "Keep current value", Run: func(w *Workspace, ctx context.Context) {
			reply, err := w.marshalSettings(ctx, []string{key, "pin"})
			w.recordCommandResult("/marshal settings "+key+" pin", reply, err)
			saved(ctx, reply, err)
		}})
	}
	provider, worker := strings.CutSuffix(r.Key, workerChoiceRow)
	if worker || r.Key == marshalChoiceRow {
		if !worker {
			provider = marshalOwnProvider(w.currentMarshalProvider())
			list.title = "Marshal · next chat start"
		} else {
			list.title = name + " · new tasks"
		}
		w.settingModels(ctx, list, rows, provider, worker, saved)
		return
	}
	makeValue := func(value string) PaletteAction {
		title := settingValue(value, r.Units)
		if value == "0" && r.Units == "workers" {
			title = "0 · Use the default limit"
		}
		if value == "" {
			title = "Clear value"
		}
		a := PaletteAction{ID: "value/" + r.Key + "/" + value, Title: title}
		if value == r.Effective {
			a.Shortcut = "current"
		}
		a.Run = func(w *Workspace, ctx context.Context) {
			if r.Key == "work-mode" {
				w.saveWorkMode(ctx, value, !w.boardWorkModeChosen())
				saved(ctx, w.GetUIState().LastOutput, nil)
				return
			}
			reply, err := w.marshalSettings(ctx, []string{r.Key, value})
			if err == nil && r.Applies != "" && !strings.Contains(reply, r.Applies) {
				reply += " Applies " + r.Applies + "."
			}
			w.recordCommandResult("/marshal settings "+r.Key, reply, err)
			saved(ctx, reply, err)
		}
		return a
	}
	d, _ := settingscatalog.Find(r.Key)
	values := d.Values
	switch {
	case len(values) > 0:
	case d.Kind == "integer" || strings.HasPrefix(r.Key, "thermal-") && r.Key != "thermal-enabled":
		n, _ := strconv.Atoi(r.Effective)
		steps := []int{n, max(0, n-1), n + 1, 0, 1, 2, 3, 5, 10, 15, 30, 60, 120, 300, 600, 900}
		switch r.Key {
		case "thermal-trigger", "thermal-release":
			// Steps of five degrees over the temperatures that a machine reaches.
			steps = []int{n, 60, 65, 70, 75, 80, 85, 90, 95, 100}
		case "thermal-window":
			steps = []int{n, 5, 10, 15, 20, 30, 45, 60}
		}
		for _, v := range steps {
			if !slices.Contains(values, strconv.Itoa(v)) && (!strings.HasPrefix(r.Key, "thermal-") || v > 0 && (r.Key != "thermal-window" || v <= 60)) {
				values = append(values, strconv.Itoa(v))
			}
		}
		list.custom = makeValue
	case d.Kind == "text" || r.Key == "failover-order":
		list.custom = makeValue
		values = []string{""}
		if r.Key == "failover-order" {
			values = append(values, "claude,codex,agy,opencode", "codex,claude,agy,opencode")
		}
	case r.Key == "memory-channel":
		values = []string{"auto", "off", "system-prompt", "project-doc", "prompt", "developer-instructions", "marshal-dir"}
	case r.Key == settingscatalog.ConsolePreferenceKey:
		values = []string{settingscatalog.ConsolePreferenceReset}
	case r.Key == "display-theme":
		values = []string{"default", "light", "monochrome", "high-contrast", "no-color"}
	case r.Key == settingscatalog.CrashReportsKey:
		values = settingscatalog.CrashReportsValues
	case r.Key == settingscatalog.CodexHomeKey:
		values = append([]string{settingscatalog.CodexHomeStart}, settingscatalog.CodexHomeLabels()...)
	default:
		values = []string{"on", "off"}
	}
	if list.custom != nil {
		list.hint = "Choose or type a value · Enter saves"
	}
	for _, value := range values {
		a := makeValue(value)
		if reason := d.LockedValues[value]; reason != "" {
			a.Disabled, a.Reason = true, reason
		}
		rows = append(rows, a)
	}
	for _, value := range slices.Sorted(maps.Keys(d.LockedValues)) {
		if slices.Contains(values, value) {
			continue
		}
		title := value
		if r.Key == "work-mode" {
			title = lockedAutoLabel
		}
		rows = append(rows, PaletteAction{ID: "value/" + r.Key + "/" + value, Title: title, Disabled: true, Reason: d.LockedValues[value] + "."})
	}
	w.palette.OpenList(list, rows)
}

// Load the installed engine's choices off the input loop. Escape or another
// list cancels presentation of a late result.
func (w *Workspace) settingModels(ctx context.Context, list paletteList, rows []PaletteAction, provider string, worker bool, saved func(context.Context, string, error)) {
	w.palette.OpenList(list, []PaletteAction{{Title: "Looking up models…", Disabled: true}})
	loading := w.palette.list
	target := ""
	if !worker {
		target = w.modelRestartTarget(provider)
	}
	load := func(ctx context.Context) {
		lookup, cancel := context.WithTimeout(ctx, marshalOfferTimeout)
		defer cancel()
		add := func(model, level string) {
			title := model + " · " + level
			a := PaletteAction{Title: title, ID: "choice/" + title}
			if worker {
				a.Run = func(w *Workspace, ctx context.Context) {
					reply, _, err := w.commitWorkerChoice(ctx, provider, model, level, nil)
					w.recordCommandResult("/model "+provider, reply, err)
					saved(ctx, reply, err)
				}
			} else {
				save := func(w *Workspace, ctx context.Context, restart bool) {
					m, e := model, level
					if m == "default" {
						m = ""
					}
					if e == "default" {
						e = ""
					}
					reply, _, err := w.commitMarshalOwn(ctx, provider, marshalOwnChange{model: &m, effort: &e, bindProvider: true})
					if err == nil && restart {
						reply = w.restartForModel(ctx, provider, target)
					}
					w.recordCommandResult("/marshal model", reply, err)
					if !restart {
						saved(ctx, reply, err)
					}
				}
				a.Run = func(w *Workspace, ctx context.Context) { save(w, ctx, false) }
				if target != "" {
					rows = append(rows, a)
					a.ID += "/restart"
					a.Title += " · Save and restart chat now"
					a.Run = func(w *Workspace, ctx context.Context) { save(w, ctx, true) }
				}
			}
			rows = append(rows, a)
		}
		if worker {
			add("default", "default")
			add("none", "none")
			if w.runtime != nil && w.runtime.Marshal() != nil && w.runtime.Marshal().WorkerModels != nil {
				catalog, err := w.runtime.Marshal().WorkerModels(lookup, provider)
				if err == nil {
					for _, m := range catalog.Models {
						add(m.ID, "none")
						for _, level := range m.Efforts {
							add(m.ID, level)
						}
					}
				}
				if err != nil || len(catalog.Models) == 0 {
					rows = append(rows, PaletteAction{Disabled: true, Title: "No models listed. Check the engine and try again."})
				}
			}
		} else {
			add("default", "default")
			offer, err := askMarshalOffer(lookup, provider)
			if err != nil {
				rows = append(rows, PaletteAction{Disabled: true, Title: err.Error()})
			} else {
				for _, model := range offer.models {
					add(model, "default")
					for _, level := range offer.effortsFor(model) {
						add(model, level)
					}
				}
			}
		}
		w.postUI(ctx, func() {
			if w.palette.list == loading {
				w.palette.SetActions(rows)
				w.requestRepaint()
			}
		})
	}
	if w.uiEvents == nil {
		load(ctx)
	} else {
		w.startBackground(ctx, load)
	}
}
