package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// What the Web Board shows and changes about engines: the models that each
// installed engine offers, and which engine is the Marshal.

const (
	webEnginesKeep  = 30 * time.Minute
	webEnginesRetry = 5 * time.Minute // after an engine could not be asked
	webEngineWait   = time.Minute     // for one engine's answer
)

// webEngineState holds the lists that were read last.
type webEngineState struct {
	mu      sync.Mutex
	lists   map[string]settingscatalog.EngineChoices
	talked  map[string]settingscatalog.EngineChoices // what each engine offered in its last conversation
	next    map[string]time.Time                     // when to ask an engine again
	reading bool

	switches []*webEngineSwitch
	openings []*webOpening
}

// webEngineCatalog asks an installed engine what it offers. No session starts,
// and it is the list that a chosen worker model is checked against. Tests
// replace it.
var webEngineCatalog = func(ctx context.Context, w *Workspace, provider string) (providers.Catalog, error) {
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	if rt == nil {
		return providers.Catalog{}, errNoRuntime
	}
	service := rt.Marshal()
	if service == nil || service.WorkerModels == nil {
		return providers.Catalog{}, errNoRuntime
	}
	return service.WorkerModels(ctx, provider)
}

// refreshWebEngines reads the lists that are missing or old, in the background:
// an engine may take seconds to answer, and a frame never waits for that.
func (w *Workspace) refreshWebEngines(now time.Time) {
	installed := w.installedProviders()
	var due []string
	s := &w.webEngines
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, provider := range app.MarshalProviders() {
		if installed[provider] && !now.Before(s.next[provider]) {
			due = append(due, provider)
		}
	}
	if len(due) == 0 || s.reading {
		return
	}
	s.reading = w.startBackground(w.workers.context(), func(ctx context.Context) {
		defer func() {
			s.mu.Lock()
			s.reading = false
			s.mu.Unlock()
		}()
		for _, provider := range due {
			if ctx.Err() != nil {
				return
			}
			w.readWebEngine(ctx, provider)
		}
	})
}

func (w *Workspace) readWebEngine(ctx context.Context, provider string) {
	ctx, cancel := context.WithTimeout(ctx, webEngineWait)
	defer cancel()
	catalog, err := webEngineCatalog(ctx, w, provider)
	s := &w.webEngines
	s.mu.Lock()
	if s.next == nil {
		s.next, s.lists = map[string]time.Time{}, map[string]settingscatalog.EngineChoices{}
	}
	read := err == nil && len(catalog.Models) > 0
	if read {
		s.next[provider] = boardNow().Add(webEnginesKeep)
		s.lists[provider] = engineChoices(provider, catalog)
	} else {
		// A list that was read earlier stays.
		s.next[provider] = boardNow().Add(webEnginesRetry)
	}
	s.mu.Unlock()
	if read {
		w.requestRepaint()
	}
}

// engineChoices is a list as the page shows it. The levels are those of all its
// models, in the order in which the engine names them.
func engineChoices(provider string, catalog providers.Catalog) settingscatalog.EngineChoices {
	out := settingscatalog.EngineChoices{
		Model: settingscatalog.EngineOptions{Options: []settingscatalog.EngineOption{}},
		Level: settingscatalog.EngineOptions{Options: []settingscatalog.EngineOption{}},
	}
	var levels []string
	for _, m := range catalog.Models {
		name := m.Name
		if name == "" || name == m.ID {
			name = v2ModelName(provider, m.ID)
			if name == m.ID && provider == "claude" {
				name = strings.ToUpper(name[:1]) + name[1:] // "opus" is Opus
			}
		}
		out.Model.Options = append(out.Model.Options, settingscatalog.EngineOption{ID: m.ID, Name: name, Levels: slices.Clone(m.Efforts)})
		for _, level := range m.Efforts {
			if !slices.Contains(levels, level) {
				levels = append(levels, level)
				out.Level.Options = append(out.Level.Options, settingscatalog.EngineOption{ID: level, Name: level})
			}
		}
	}
	return out
}

// webEngineTalked keeps the models that the engine of a conversation offers in
// it. They can be others than those of its catalog, and they are what can be
// chosen when the owner comes back to this engine.
func (w *Workspace) webEngineTalked(facts *control.SessionFacts) {
	if facts == nil || facts.Provider == "" || len(facts.Model.Options) == 0 {
		return
	}
	options := func(from []control.Choice) (out []settingscatalog.EngineOption) {
		for _, o := range from {
			if o.Forbidden == "" {
				out = append(out, settingscatalog.EngineOption{ID: string(o.ID), Name: cmp.Or(o.Name, string(o.ID)), Meaning: string(o.Meaning)})
			}
		}
		return out
	}
	list := settingscatalog.EngineChoices{Model: settingscatalog.EngineOptions{Options: options(facts.Model.Options)}, Level: settingscatalog.EngineOptions{Options: options(facts.Level.Options)}}
	s := &w.webEngines
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.talked == nil {
		s.talked = map[string]settingscatalog.EngineChoices{}
	}
	s.talked[string(facts.Provider)] = list
}

// webTalkedModel is the name of a model that the engine offered in its last
// conversation, or "".
func (w *Workspace) webTalkedModel(provider, id string) string {
	s := &w.webEngines
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.talked[provider].Model.Options {
		if o.ID == id {
			return o.Name
		}
	}
	return ""
}

// webEngineRows adds the lists and the row of the Marshal's engine to the
// settings of the page. The terminal has its own picker for the engine.
func (w *Workspace) webEngineRows(b *vm.Board) {
	s := &w.webEngines
	s.mu.Lock()
	if len(s.lists) > 0 {
		b.Settings.Engines = make(map[string]settingscatalog.EngineChoices, len(s.lists))
		for provider, list := range s.lists {
			b.Settings.Engines[provider] = list
		}
	}
	b.Settings.Talked = maps.Clone(s.talked)
	s.mu.Unlock()
	current := w.currentMarshalProvider()
	if current == "" || len(b.Settings.Rows) == 0 {
		return // chosen on the first start, or no settings to show
	}
	row := settingscatalog.Row{
		Key: settingscatalog.MarshalEngineKey, Value: current, Effective: current, Next: current,
		Scope: "project", Source: "project", Applies: "now. An open conversation goes on with the new engine",
	}
	if queued := w.queuedMarshalProvider(); queued != "" {
		row.Next, row.Applies = queued, "when the Marshal's running step ends"
	} else if why := w.marshalEngineHeld(); why != "" {
		row.LockedReason = why
	} else if installed := w.installedProviders(); installed != nil && !slices.ContainsFunc(app.PlannerProviders(), func(p string) bool {
		return p != current && installed[p] && !app.AgyCannotPlan(p)
	}) {
		row.LockedReason = "no other engine that can be the Marshal is installed"
	}
	b.Settings.Rows = append(slices.Clone(b.Settings.Rows), row)
}

// marshalEngineHeld is why the engine cannot be changed at this moment: the
// change closes the chat, and what is open in it would be lost. A running step
// is no reason, because the change waits for its end.
func (w *Workspace) marshalEngineHeld() string {
	w.say.mu.Lock()
	sending := len(w.say.pending)+len(w.say.opening) > 0
	w.say.mu.Unlock()
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if !w.nativeChatLiveLocked() {
		return ""
	}
	busy, _ := w.chat.tr.(interface{ InFlight() bool })
	switch {
	case len(w.chat.asks) > 0:
		return "the Marshal waits for your answer. Its engine can be changed after it"
	case sending, w.chat.turnRunning, w.chat.view.Thinking(), busy != nil && busy.InFlight():
		return "the Marshal is answering. Its engine can be changed after the answer"
	}
	return ""
}

// webMarshalEngineCapability offers the engines that can be the Marshal now.
func (w *Workspace) webMarshalEngineCapability(ctx context.Context, revision int64) []webboard.SettingCapability {
	current := w.currentMarshalProvider()
	if current == "" || w.attachedWindow() || w.marshalEngineHeld() != "" || w.workModeChoicePending(ctx) {
		return nil
	}
	installed := w.installedProviders()
	limited := map[string]bool{}
	now := time.Now()
	for _, p := range webTeamParts.providers(ctx, w) {
		limited[providerWorker(p.Provider)] = providerInLimit(p, now)
	}
	values, other := []string{}, false
	for _, provider := range app.PlannerProviders() {
		if provider == current || installed[provider] && !limited[provider] && !app.AgyCannotPlan(provider) {
			values = append(values, provider)
			other = other || provider != current
		}
	}
	if !other {
		return nil
	}
	return []webboard.SettingCapability{{
		Op: "settings/set", Target: webboard.Target{Kind: "setting", ID: settingscatalog.MarshalEngineKey},
		Revision: revision, Values: values, MarshalProvider: current,
	}}
}

// webMarshalEngine makes the chosen engine the Marshal. The request is journaled
// like the Marshal's own model.
func (w *Workspace) webMarshalEngine(a webboard.Action, i store.WebIntent) webboard.Result {
	var st *store.Store
	result := a.Commit(func() webboard.Result {
		w.mu.RLock()
		st = w.store
		current := st != nil && w.settingsProjectLocked() == i.ProjectID && webboard.SettingsEpoch(w.webSettingsFenceLocked()) == i.ProjectEpoch
		w.mu.RUnlock()
		if !current {
			return refused("The project changed before the setting was applied.")
		}
		if err := st.StartWebRequest(context.Background(), i, i.Key); err != nil {
			return refused("The settings journal could not be recorded.")
		}
		return webboard.Result{Status: "started"}
	})
	if result.Status != "started" {
		return result
	}
	var text string
	err := errors.New("the Marshal's engine changed meanwhile. Look at it and choose again")
	if w.currentMarshalProvider() == i.MarshalProvider {
		text, err = w.switchMarshalEngine(w.workers.context(), i.Value, true)
	}
	receipt := store.WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Revision: i.Revision, Effects: []string{i.Key}, Result: text}
	result = webboard.Result{Status: "done", Text: text}
	if err != nil {
		text = webSentence(err)
		receipt.Status, receipt.Code, receipt.Effects, receipt.Result = "refused", "refused", []string{}, text
		result = refused(text)
	}
	_ = st.FinishWebRequest(context.Background(), i, receipt)
	w.requestRepaint()
	return result
}

// webSentence is an error as the page shows it.
func webSentence(err error) string {
	text := strings.TrimSuffix(webWords(textForSource(commandSourceWeb, RedactContent(err.Error(), nil))), ".")
	if text == "" {
		return "Marshal could not do this."
	}
	return strings.ToUpper(text[:1]) + text[1:] + "."
}

// switchMarshalEngine is the terminal's choice in its engine picker: refused for
// an engine that cannot be the Marshal now, and kept for the end of the running
// step where wait is set. Nothing of the current conversation is touched before
// all of that is known.
func (w *Workspace) switchMarshalEngine(ctx context.Context, provider string, wait bool) (string, error) {
	if !slices.Contains(app.PlannerProviders(), provider) || app.AgyCannotPlan(provider) {
		return "", errors.New("this engine cannot be the Marshal")
	}
	name, current := marshalDisplayName(provider), w.currentMarshalProvider()
	if provider == current {
		w.clearQueuedMarshal()
		return "The Marshal stays " + name + ".", nil
	}
	if _, err := project.FindBinary(provider); err != nil {
		return "", fmt.Errorf("%s is not installed on this computer", name)
	}
	for _, c := range boardMarshalCandidates(w, ctx) {
		if c.provider == provider && c.out {
			return "", errors.New(strings.TrimSpace(pickerRefusal(c, time.Now())))
		}
	}
	if why := w.marshalEngineHeld(); why != "" {
		return "", errors.New(why)
	}
	m := w.marshalSession()
	m.mu.Lock()
	busy := m.marshalStepLocked()
	if busy && wait {
		m.nextProvider = provider
	}
	m.mu.Unlock()
	if busy && wait {
		return "The Marshal is in the middle of a step. " + name + " takes over when it ends.", nil
	}
	if busy {
		return "", errors.New("the Marshal is in the middle of a step. Choose again when it ends")
	}
	text, err := w.marshalSetModel(byOwner(ctx), []string{provider})
	return textForSource(commandSourceWeb, text), err
}
