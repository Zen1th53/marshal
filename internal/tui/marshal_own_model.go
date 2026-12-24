package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/claude"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/worker"
)

// The Marshal's own model and effort: an owner setting (marshal-model,
// marshal-effort) for the Marshal chat, the planner. It is not the workers'
// model. One resolver (marshalOwn) answers what the owner chose and which
// default applies without a choice; /marshal settings, the m picker, the Web
// Board and the chat launch all read it, so what the Board shows is what the
// chat starts with. The choice is made for the provider that is the Marshal,
// is checked against what that provider's installed CLI offers, and applies
// to the next start of the Marshal chat.

// marshalOwn is the Marshal's own model and effort on one provider.
type marshalOwn struct {
	provider string // claude, codex, agy or opencode
	name     string
	// notApplicable says why this provider takes no such choice; "" when
	// it does.
	notApplicable string
	// unread is set when the settings could not be read: the choice is
	// unknown, which is not the same as no choice.
	unread bool
	// model and effort are the owner's choice; "" is no choice.
	model, effort string
	// modelDefault and effortDefault name what applies without a choice.
	modelDefault, effortDefault string
	// prefModel is the model chosen with /model select for this provider,
	// which the chat runs when the owner chose no Marshal model.
	prefModel string
}

func marshalOwnKey(key string) bool {
	k := settingscatalog.Canonical(key)
	return k == settingscatalog.MarshalModelKey || k == settingscatalog.MarshalEffortKey
}

// marshalOwnProvider is provider's id as the choice is stored under.
func marshalOwnProvider(provider string) string {
	if id := canonicalNeutralProvider(provider); id != "" {
		return id
	}
	return providerWorker(provider)
}

// errMarshalOwnUnread is every failure to read the settings the choice lives
// in. It is plain on purpose: the cause can carry a file path.
var errMarshalOwnUnread = errors.New("the Marshal's model and effort setting could not be read")

// marshalOwnUnreadText is what the Board shows in place of a choice it could
// not read.
const marshalOwnUnreadText = "unknown (the settings could not be read; try again)"

// marshalOwnRead reads the project's settings once. Tests replace it.
var marshalOwnRead = func(ctx context.Context, st *store.Store, projectID string) (store.MarshalRecord[marshal.Settings], error) {
	return st.GetMarshalSettings(ctx, projectID)
}

// marshalOwnRecord is one read of the settings the choice lives in. Without
// a project there are no settings and so no choice; a failed read is
// errMarshalOwnUnread, never "no choice".
func (w *Workspace) marshalOwnRecord(ctx context.Context) (store.MarshalRecord[marshal.Settings], error) {
	none := store.MarshalRecord[marshal.Settings]{Value: marshal.DefaultSettings()}
	if w == nil {
		return none, nil
	}
	w.mu.RLock()
	st, projectID := w.store, w.settingsProjectLocked()
	w.mu.RUnlock()
	if st == nil || projectID == "" {
		return none, nil
	}
	rec, err := marshalOwnRead(ctx, st, projectID)
	if err != nil {
		return none, errMarshalOwnUnread
	}
	return rec, nil
}

// marshalOwnChoice is the owner's model and effort for the Marshal chat on
// provider, both from one read of the settings; "" where none was chosen for
// it. A failed read is an error, not an unset choice.
func (w *Workspace) marshalOwnChoice(ctx context.Context, provider string) (modelName, effort string, err error) {
	rec, err := w.marshalOwnRecord(ctx)
	if err != nil {
		return "", "", err
	}
	modelName, effort = rec.Value.MarshalChatChoice(marshalOwnProvider(provider))
	return modelName, effort, nil
}

// marshalOwn resolves the Marshal's own model and effort on provider from
// one read of the settings.
func (w *Workspace) marshalOwn(ctx context.Context, provider string) marshalOwn {
	rec, err := w.marshalOwnRecord(ctx)
	return w.marshalOwnFor(ctx, provider, rec.Value, err)
}

// marshalOwnFor resolves the Marshal's own model and effort on provider from
// settings already read; readErr says that read failed.
func (w *Workspace) marshalOwnFor(ctx context.Context, provider string, settings marshal.Settings, readErr error) marshalOwn {
	id := marshalOwnProvider(provider)
	o := marshalOwn{provider: id, name: marshalDisplayName(id)}
	switch id {
	case "claude", "codex":
	case "opencode":
		o.notApplicable = "OpenCode takes its model from /model select opencode and has no effort setting"
		return o
	case "agy":
		o.notApplicable = "the Antigravity Marshal runs Gemini 4 Neon at high effort"
		return o
	default:
		o.name = "the Marshal"
		o.notApplicable = "no Marshal provider is chosen yet"
		return o
	}
	if readErr != nil {
		o.unread = true
	} else {
		o.model, o.effort = settings.MarshalChatChoice(id)
	}
	var pref model.ExecutionModelPreference
	if w != nil && w.runtime != nil {
		if id == "claude" {
			pref, _ = w.runtime.ClaudeModelPreference(ctx)
		} else {
			pref, _ = w.runtime.CodexModelPreference(ctx)
		}
	}
	o.prefModel = strings.TrimSpace(pref.Model)
	o.modelDefault = marshalDefaultModels[id] + " (preferred when offered; otherwise another strong model)"
	if o.prefModel != "" {
		o.modelDefault = o.prefModel + " (chosen with /model select " + id + ")"
	}
	o.effortDefault = o.name + "'s own default"
	if id == "codex" {
		// marshalChatLaunchArgs: the Codex Marshal plans at high effort
		// unless /effort chose another.
		o.effortDefault = "high (MARSHAL's default for the Marshal chat)"
		if pref.Effort != "" {
			o.effortDefault = pref.Effort + " (chosen with /effort)"
		}
	}
	return o
}

// blocked says why nothing can be chosen here now: the provider takes no
// such choice, or the settings could not be read. "" when a choice can be
// made.
func (o marshalOwn) blocked() string {
	if o.notApplicable != "" {
		return o.notApplicable
	}
	if o.unread {
		return "the settings could not be read; try again"
	}
	return ""
}

func (o marshalOwn) text(choice, def string) string {
	if o.notApplicable != "" {
		return "not applicable (" + o.notApplicable + ")"
	}
	if o.unread {
		return marshalOwnUnreadText
	}
	if choice != "" {
		return choice
	}
	return "default: " + def
}

// modelText and effortText are what the Board shows: the owner's choice, or
// the default that applies, by name.
func (o marshalOwn) modelText() string  { return o.text(o.model, o.modelDefault) }
func (o marshalOwn) effortText() string { return o.text(o.effort, o.effortDefault) }

// marshalOffer is what a provider's installed CLI offers the Marshal chat.
type marshalOffer struct {
	// models are the models the CLI names; no other name is accepted,
	// because nothing says another name exists.
	models []string
	// efforts are the efforts the CLI lists per model (Codex).
	efforts map[string][]string
	// general are the efforts the CLI lists for all its models together,
	// when it does not say which model takes which (Claude Code).
	general []string
	// def is the model the CLI would use itself, when it says.
	def string
}

func (o marshalOffer) offersModel(name string) bool { return slices.Contains(o.models, name) }

func (o marshalOffer) allowedModels() string { return strings.Join(o.models, ", ") }

// effortsFor are the efforts offered for modelName, or for the CLI's own
// default model when modelName is "".
func (o marshalOffer) effortsFor(modelName string) []string {
	if e := o.efforts[firstNonEmpty(modelName, o.def)]; len(e) > 0 {
		return e
	}
	return o.general
}

// perModel reports whether the CLI itself says modelName takes effort; false
// when the effort is only on the list the CLI gives for all its models.
func (o marshalOffer) perModel(modelName, effort string) bool {
	return slices.Contains(o.efforts[firstNonEmpty(modelName, o.def)], effort)
}

const marshalOfferTimeout = 20 * time.Second

// errMarshalOfferNotInstalled is marshalModelOffer's answer when the
// provider's CLI is not on this computer.
var errMarshalOfferNotInstalled = errors.New("provider CLI is not installed")

// marshalModelOffer asks provider's installed CLI which models and efforts
// it offers. It starts no session: Claude Code is read from its --help (the
// aliases and effort levels it names), Codex from its model catalog. Its
// errors are raw; askMarshalOffer is what callers use. Tests replace it.
var marshalModelOffer = func(ctx context.Context, provider string) (marshalOffer, error) {
	binary, err := project.FindBinary(provider)
	if err != nil {
		return marshalOffer{}, errMarshalOfferNotInstalled
	}
	runner := worker.New(marshalOfferTimeout, 2*time.Second, 1<<20)
	switch provider {
	case "claude":
		aliases, efforts, err := claude.HelpModels(ctx, binary, runner)
		if err != nil {
			return marshalOffer{}, err
		}
		return marshalOffer{models: aliases, general: efforts}, nil
	case "codex":
		p, ok := providers.Get(provider)
		if !ok {
			return marshalOffer{}, providers.ErrUnknownProvider
		}
		catalog, err := p.Models(ctx, binary, runner)
		if err != nil {
			return marshalOffer{}, err
		}
		o := marshalOffer{def: catalog.Default, efforts: map[string][]string{}}
		for _, m := range catalog.Models {
			o.models = append(o.models, m.ID)
			o.efforts[m.ID] = m.Efforts
		}
		return o, nil
	}
	return marshalOffer{}, providers.ErrUnknownProvider
}

// askMarshalOffer is marshalModelOffer with its failure in plain words: the
// provider is not installed, did not answer in time, could not be started or
// listed no models. The raw error is never shown: a failed start names the
// program's absolute path.
func askMarshalOffer(ctx context.Context, provider string) (marshalOffer, error) {
	name := marshalDisplayName(provider)
	ctx, cancel := context.WithTimeout(ctx, marshalOfferTimeout)
	defer cancel()
	offer, err := marshalModelOffer(ctx, provider)
	switch {
	case errors.Is(err, errMarshalOfferNotInstalled):
		return marshalOffer{}, errors.New(name + " is not installed")
	case err != nil && ctx.Err() != nil:
		return marshalOffer{}, errors.New(name + " did not answer in time")
	case err != nil:
		return marshalOffer{}, errors.New(name + " could not be started")
	case len(offer.models) == 0:
		return marshalOffer{}, errors.New(name + " listed no models")
	}
	return offer, nil
}

// marshalDefaultModels are the models the Marshal chat runs when the owner
// chose none (neither marshal-model nor /model select): claude plans on opus
// and codex on gpt-6.2-sol. They are launch arguments only; nothing is saved,
// so no project setting is created by them.
var marshalDefaultModels = map[string]string{"claude": "opus", "codex": "gpt-6.2-sol"}

// marshalDefaultModel is the default model of provider's Marshal chat when its
// installed CLI offers it, "" otherwise (the CLI then runs its own default).
func marshalDefaultModel(ctx context.Context, provider string) string {
	id := marshalOwnProvider(provider)
	want := marshalDefaultModels[id]
	if want == "" {
		return ""
	}
	offer, err := askMarshalOffer(ctx, id)
	if err != nil || !offer.offersModel(want) {
		return ""
	}
	return want
}

// marshalOwnApplies is the sentence every change ends with.
const marshalOwnApplies = "This applies to the next start of the Marshal chat; a chat that is running keeps what it started with."

// marshalOwnWorkModeFirst refuses a choice made before a new project's work
// mode: saving it would create the project's settings, which ends the
// first-start question and leaves the mode on Auto unasked.
func marshalOwnWorkModeFirst() string {
	if marshal.AutoLocked() {
		return "choose the work mode first: on the Board press m for Manual (Auto is locked and comes back soon). Nothing was saved; set the Marshal's model and effort after that"
	}
	return "choose the work mode first: on the Board press a for Auto or m for Manual, or run /marshal settings work-mode auto|manual. Nothing was saved; set the Marshal's model and effort after that"
}

// marshalOwnChange is one change of the Marshal's own model and effort.
var errMarshalOwnProviderChanged = errors.New("the Marshal provider changed; preview the setting again")

type marshalOwnChange struct {
	bindProvider bool
	// model and effort: nil leaves the value as it is, "" returns to the
	// default.
	model, effort *string
	// offer is what the caller already read from the provider's CLI, or
	// nil to ask now.
	offer *marshalOffer
	// revision, when set, is the settings revision the owner saw (the Web
	// Board): a change made against another one is refused.
	revision *int64
}

// saveMarshalOwn records the owner's model and effort for the Marshal chat
// on provider. A nil value is left as it is and "" returns to the default.
// A value the provider's CLI does not offer is refused with the values it
// does offer, and nothing is saved; so is every value when the CLI cannot
// be asked. offer is what the caller already read, or nil to ask now.
func (w *Workspace) saveMarshalOwn(ctx context.Context, provider string, modelName, effort *string, offer *marshalOffer) (string, error) {
	answer, _, err := w.commitMarshalOwn(ctx, provider, marshalOwnChange{model: modelName, effort: effort, offer: offer})
	return answer, err
}

// commitMarshalOwn is saveMarshalOwn; it also returns the settings revision
// after the change. Every error it returns is plain text for the Board.
func (w *Workspace) commitMarshalOwn(ctx context.Context, provider string, c marshalOwnChange) (string, int64, error) {
	if w.runtime == nil || w.runtime.Marshal() == nil {
		return "", 0, errors.New("no project is open; reopen MARSHAL in an initialized project")
	}
	service := w.runtime.Marshal()
	// One read: the model, the effort and the revision the change is
	// committed against all come from it.
	record, err := marshalOwnRead(ctx, service.Store, service.ProjectID)
	if err != nil {
		return "", 0, fmt.Errorf("%w, so nothing was changed", errMarshalOwnUnread)
	}
	if c.revision != nil && *c.revision != record.Revision {
		return "", record.Revision, errors.New("the settings changed since the page showed them, so nothing was saved; look again and repeat")
	}
	if c.bindProvider && (provider == "" || provider != marshalOwnProvider(w.currentMarshalProvider())) {
		return "", record.Revision, errMarshalOwnProviderChanged
	}
	modelName, effort, offer := c.model, c.effort, c.offer
	own := w.marshalOwnFor(ctx, provider, record.Value, nil)
	wantsValue := (modelName != nil && *modelName != "") || (effort != nil && *effort != "")
	if own.notApplicable != "" {
		if wantsValue {
			return "", record.Revision, fmt.Errorf("the Marshal's own model and effort are not applicable: %s", own.notApplicable)
		}
		return "Nothing to reset: the Marshal's own model and effort are not applicable (" + own.notApplicable + ").", record.Revision, nil
	}
	if !wantsValue && record.Value.MarshalModelProvider != own.provider {
		return fmt.Sprintf("Nothing to reset: no model or effort is chosen for the Marshal on %s. Model: %s · effort: %s.", own.name, own.modelText(), own.effortText()), record.Revision, nil
	}
	// A new project answers the work-mode question before anything creates
	// its settings (store.ProjectNeedsWorkModeChoice).
	pending, err := service.Store.ProjectNeedsWorkModeChoice(ctx, service.ProjectID)
	if err != nil {
		return "", record.Revision, fmt.Errorf("%w, so nothing was changed", errMarshalOwnUnread)
	}
	if pending {
		return "", record.Revision, errors.New(marshalOwnWorkModeFirst())
	}
	if wantsValue && offer == nil {
		asked, err := askMarshalOffer(ctx, own.provider)
		if err != nil {
			return "", record.Revision, fmt.Errorf("%v, so its models and efforts could not be checked and nothing was changed", err)
		}
		offer = &asked
	}
	next := record.Value
	next.BindMarshalChatChoice(own.provider)
	note := ""
	if modelName != nil {
		if *modelName != "" && !offer.offersModel(*modelName) {
			allowed := offer.allowedModels()
			if allowed == "" {
				return "", record.Revision, fmt.Errorf("%s listed no models, so model %q could not be checked and nothing was changed", own.name, *modelName)
			}
			return "", record.Revision, fmt.Errorf("%s does not offer model %q; allowed: %s", own.name, *modelName, allowed)
		}
		if next, err = settingscatalog.Apply(next, settingscatalog.MarshalModelKey, *modelName); err != nil {
			return "", record.Revision, err
		}
	}
	effortModel := firstNonEmpty(next.MarshalModel, own.prefModel)
	switch {
	case effort != nil:
		if *effort != "" {
			allowed := offer.effortsFor(effortModel)
			if len(allowed) == 0 {
				return "", record.Revision, fmt.Errorf("%s lists no effort levels, so effort %q could not be checked and nothing was changed", own.name, *effort)
			}
			if !slices.Contains(allowed, *effort) {
				return "", record.Revision, fmt.Errorf("%s does not offer effort %q; allowed: %s", own.name, *effort, strings.Join(allowed, ", "))
			}
		}
		if next, err = settingscatalog.Apply(next, settingscatalog.MarshalEffortKey, *effort); err != nil {
			return "", record.Revision, err
		}
	case next.MarshalEffort != "" && modelName != nil && *modelName != "":
		// An effort chosen for the previous model is kept only when the
		// new model offers it too.
		if allowed := offer.effortsFor(effortModel); len(allowed) > 0 && !slices.Contains(allowed, next.MarshalEffort) {
			note = fmt.Sprintf(" Effort %s is not offered for this model, so the effort returns to the default.", next.MarshalEffort)
			if next, err = settingscatalog.Apply(next, settingscatalog.MarshalEffortKey, ""); err != nil {
				return "", record.Revision, err
			}
		}
	}
	if offer != nil && next.MarshalEffort != "" && !offer.perModel(effortModel, next.MarshalEffort) {
		// Said, not hidden: the CLI names its effort levels for all its
		// models together, so the pair was checked only that far.
		note += fmt.Sprintf(" %s lists its effort levels for all its models together and does not say which model takes which, so it is %s that decides at the chat's start whether this model runs at %s.", own.name, own.name, next.MarshalEffort)
	}
	if c.bindProvider && provider != marshalOwnProvider(w.currentMarshalProvider()) {
		return "", record.Revision, errMarshalOwnProviderChanged
	}
	revision := record.Revision
	if next.MarshalModel != record.Value.MarshalModel || next.MarshalEffort != record.Value.MarshalEffort || next.MarshalModelProvider != record.Value.MarshalModelProvider {
		var changes []store.SettingChange
		revision, changes, err = service.Store.CommitMarshalSettings(ctx, service.ProjectID, next, record.Revision, "owner")
		if err != nil {
			if errors.Is(err, model.ErrConflict) {
				return "", record.Revision, errors.New("the settings changed meanwhile, so nothing was saved; look again and repeat")
			}
			return "", record.Revision, errors.New("the settings could not be saved, so nothing was changed")
		}
		for _, change := range changes {
			if change.Revision == revision {
				w.publishSettingChange(change)
			}
		}
		// The Board's rows for these two settings are described when it
		// probes (describeOwnRowsForWeb): probe again on the next frame,
		// so the Web Board does not show the old choice meanwhile.
		w.v2m.mu.Lock()
		w.v2m.key = ""
		w.v2m.mu.Unlock()
	}
	if wantsValue && revision == record.Revision {
		// The same choice again: the owner keeps it, so Marshal leaves it alone.
		keys := []string{settingscatalog.MarshalModelKey, settingscatalog.MarshalEffortKey}
		if err := app.PinSettings(ctx, service.Store, service.ProjectID, "owner", keys, revision); err != nil {
			if errors.Is(err, model.ErrConflict) {
				return "", revision, errors.New("the settings changed meanwhile, or their history cannot be read, so your choice was not recorded; look again and repeat")
			}
			return "", revision, errors.New("your choice could not be recorded, so nothing was changed")
		}
		w.v2m.mu.Lock()
		w.v2m.key = ""
		w.v2m.mu.Unlock()
	}
	unchecked := ""
	if modelName != nil {
		if w.runtime.RoleModelCheck(ctx, "planner", own.provider, *modelName) != "" {
			// First, because the Board shows only the beginning of an answer.
			unchecked = "This model is not checked yet: with your next message a card offers the check, one click. "
		}
	}
	// What was saved is what is shown: no second read.
	own = w.marshalOwnFor(ctx, provider, next, nil)
	return unchecked + fmt.Sprintf("The Marshal on %s: model %s · effort %s.%s %s", own.name, own.modelText(), own.effortText(), note, marshalOwnApplies), revision, nil
}

// marshalOwnSetting answers /marshal settings marshal-model|marshal-effort
// [value] for the provider that is the Marshal now.
func (w *Workspace) marshalOwnSetting(ctx context.Context, args []string) (string, error) {
	key := settingscatalog.Canonical(args[0])
	isModel := key == settingscatalog.MarshalModelKey
	provider := w.currentMarshalProvider()
	if len(args) == 1 {
		own := w.marshalOwn(ctx, provider)
		now, what := own.effortText(), "effort"
		if isModel {
			now, what = own.modelText(), "model"
		}
		usage := fmt.Sprintf("usage: /marshal settings %s <%s|default> · now for %s: %s", key, what, own.name, now)
		if own.notApplicable == "" {
			allowed := "unknown"
			if offer, err := askMarshalOffer(ctx, own.provider); err != nil {
				allowed = "unknown (" + err.Error() + ")"
			} else if isModel {
				allowed = firstNonEmpty(offer.allowedModels(), allowed)
			} else {
				allowed = firstNonEmpty(strings.Join(offer.effortsFor(firstNonEmpty(own.model, own.prefModel)), ", "), allowed)
			}
			usage += " · allowed: " + allowed
		}
		return "", errors.New(usage + " · applies to the next start of the Marshal chat")
	}
	if _, proposed := ctx.Value(settingsActorKey{}).(string); proposed {
		return "", errors.New("only the owner can set the Marshal's own model and effort")
	}
	value := strings.TrimSpace(args[1])
	if strings.EqualFold(value, "default") {
		value = ""
	}
	if isModel {
		return w.saveMarshalOwn(ctx, provider, &value, nil, nil)
	}
	value = strings.ToLower(value)
	return w.saveMarshalOwn(ctx, provider, nil, &value, nil)
}

// describeMarshalOwnRows rewrites the two catalogue rows of the settings
// view for the provider that is the Marshal now: the owner's choice for it,
// or the default that applies by name, or that it is not applicable. A
// choice saved for another provider is never shown as this one's.
//
// The terminal list (web false) shows that text as the value. The Web Board
// (web true) edits the row, so its value is the choice itself ("" for none),
// the text is what is in effect, and a row that cannot be edited now says
// why.
func (w *Workspace) describeMarshalOwnRows(ctx context.Context, view *settingscatalog.Snapshot, web bool) marshalOwn {
	own := w.marshalOwn(ctx, w.currentMarshalProvider())
	locked := ""
	if web {
		switch {
		case own.notApplicable != "":
			locked = "Not applicable: " + own.notApplicable
		case own.unread:
			locked = "The settings could not be read; try again"
		case w.workModeChoicePending(ctx):
			locked = "Choose the work mode first: Auto or Manual, under Work mode and control"
			if marshal.AutoLocked() {
				locked = "Choose the work mode first: Manual, under Work mode and control"
			}
		}
	}
	for i := range view.Rows {
		r := &view.Rows[i]
		var text, choice string
		switch r.Key {
		case settingscatalog.MarshalModelKey:
			text, choice = own.modelText(), own.model
		case settingscatalog.MarshalEffortKey:
			text, choice = own.effortText(), own.effort
		default:
			continue
		}
		// Who decides the setting, or that it was changed outside Marshal,
		// follows the source and stays true for the Marshal's own choice.
		_, note, noted := strings.Cut(r.Source, " · ")
		if strings.HasPrefix(r.Source, string(store.SettingChangedOutside)) {
			note, noted = r.Source, true
		}
		r.Value, r.Effective, r.Next = text, text, text
		if web {
			r.Value, r.LockedReason = choice, locked
		}
		switch {
		case own.notApplicable != "":
			r.Source = "not applicable"
		case own.unread:
			r.Source = "settings not read"
		case choice != "":
			r.Source = "owner choice for " + own.name
		default:
			r.Source = "no choice for " + own.name
		}
		if choice == "" {
			// The value was set for another provider. The pin holds for all.
			note = strings.ReplaceAll(note, "pinned: you set this value", "pinned: you decide this setting")
		}
		if noted && own.notApplicable == "" && !own.unread {
			r.Source += " · " + note
		}
	}
	return own
}

// describeOwnRowsForWeb is describeMarshalOwnRows for the Web Board's rows,
// as the Board's probe calls it. It is assigned in init so that the probe
// does not form a package initialization cycle with the Board's keymap.
var describeOwnRowsForWeb func(w *Workspace, ctx context.Context, view *settingscatalog.Snapshot) marshalOwn

func init() {
	describeOwnRowsForWeb = func(w *Workspace, ctx context.Context, view *settingscatalog.Snapshot) marshalOwn {
		return w.describeMarshalOwnRows(ctx, view, true)
	}
}

// pickerOwn is the m picker's part for the Marshal's own model and effort:
// what is saved, what the owner staged with o and e, and the provider's
// offer, read the first time o or e is pressed. Enter on the current
// Marshal saves the staged values; Esc drops them. It is guarded by the
// picker's lock.
type pickerOwn struct {
	restartTarget string
	restart       bool
	own           marshalOwn
	model, effort string
	offer         marshalOffer
	asked         bool
	note          string
}

func (w *Workspace) newPickerOwn(ctx context.Context) *pickerOwn {
	own := w.marshalOwn(ctx, w.currentMarshalProvider())
	return &pickerOwn{restartTarget: w.modelRestartTarget(own.provider), own: own, model: own.model, effort: own.effort}
}

func (p pickerOwn) changed() bool {
	return p.model != p.own.model || p.effort != p.own.effort
}

// lines are the overlay's lines under the provider rows. onCurrent says the
// cursor is on the current Marshal's row, where Enter saves what is staged;
// on any other row Enter answers who plans and saves none of it, and the
// lines say so.
func (p pickerOwn) lines(onCurrent bool) []string {
	if p.own.notApplicable != "" {
		return []string{"", "The Marshal's own model and effort: not applicable", "  (" + p.own.notApplicable + ")"}
	}
	if p.own.unread {
		return []string{"", "The Marshal's own model and effort: " + marshalOwnUnreadText}
	}
	shown := func(staged, saved, def string) string {
		text := "default: " + def
		if staged != "" {
			text = staged
		}
		switch {
		case staged == saved:
		case onCurrent:
			text += "  (Enter saves)"
		default:
			text += "  (not saved: Enter on " + p.own.name + " saves)"
		}
		return text
	}
	out := []string{
		"",
		p.own.name + " as the Marshal, from the next chat start:",
		"  o  model   " + shown(p.model, p.own.model, p.own.modelDefault),
		"  e  effort  " + shown(p.effort, p.own.effort, p.own.effortDefault),
	}
	if p.note != "" {
		out = append(out, "  "+p.note)
	}
	return out
}

// nextPickerOption is the option after current in options, wrapping; the
// first when current is not one of them.
func nextPickerOption(options []string, current string) string {
	if len(options) == 0 {
		return ""
	}
	return options[(slices.Index(options, current)+1)%len(options)]
}

// cycleMarshalOwn stages the next model (o) or effort (e) the provider
// offers, the default first. Nothing is saved until Enter.
func (w *Workspace) cycleMarshalOwn(ctx context.Context, effort bool) {
	w.marshalPicker.mu.Lock()
	p := w.marshalPicker.cfg.own
	ask := p != nil && p.own.blocked() == "" && !p.asked
	provider := ""
	if p != nil {
		provider = p.own.provider
	}
	w.marshalPicker.mu.Unlock()
	if p == nil {
		return
	}
	var offer marshalOffer
	var err error
	if ask {
		// The CLI is asked outside the lock, never on the paint path.
		offer, err = askMarshalOffer(ctx, provider)
	}
	w.marshalPicker.mu.Lock()
	if w.marshalPicker.cfg.own != p {
		w.marshalPicker.mu.Unlock()
		return
	}
	if why := p.own.blocked(); why != "" {
		w.marshalPicker.mu.Unlock()
		w.recordBoardCommandFailure("The Marshal's model and effort are unavailable: " + why)
		return
	}
	if ask && !p.asked {
		p.asked, p.offer = true, offer
		if err != nil {
			// askMarshalOffer's errors are plain words, never a path.
			p.offer = marshalOffer{}
			p.note = err.Error() + ", so there is nothing to choose from here."
		}
	}
	if p.note != "" {
		note := p.note
		w.marshalPicker.mu.Unlock()
		w.recordBoardCommandFailure(note)
		return
	}
	if effort {
		options := append([]string{""}, p.offer.effortsFor(firstNonEmpty(p.model, p.own.prefModel))...)
		p.effort = nextPickerOption(options, p.effort)
	} else {
		p.model = nextPickerOption(append([]string{""}, p.offer.models...), p.model)
		if p.effort != "" && !slices.Contains(p.offer.effortsFor(firstNonEmpty(p.model, p.own.prefModel)), p.effort) {
			p.effort = ""
		}
	}
	w.marshalPicker.mu.Unlock()
	w.requestRepaint()
}

// applyMarshalChoiceOwn is the Marshal picker's apply: Enter on the current
// Marshal saves a staged model and effort, and every other answer is
// applyMarshalChoice's.
func (w *Workspace) applyMarshalChoiceOwn(ctx context.Context, choice string, p *pickerOwn) {
	if p == nil {
		w.applyMarshalChoice(ctx, choice)
		return
	}
	w.marshalPicker.mu.Lock()
	staged := *p
	w.marshalPicker.mu.Unlock()
	if !staged.changed() {
		w.applyMarshalChoice(ctx, choice)
		return
	}
	if choice != w.currentMarshalProvider() {
		w.applyMarshalChoice(ctx, choice)
		if choice == "" {
			w.mu.RLock()
			last := w.state.LastOutput
			w.mu.RUnlock()
			w.setOutput(last+" Its model and effort were not changed (Enter saves them).", false)
		}
		return
	}
	w.clearQueuedMarshal()
	stays := "The Marshal stays " + staged.own.name + ". "
	answer, err := w.saveMarshalOwn(ctx, staged.own.provider, &staged.model, &staged.effort, &staged.offer)
	if err != nil {
		// saveMarshalOwn's errors are plain words; the scrub is a second
		// guard, not the reason they are safe.
		w.setOutput(stays+"Its model and effort were not changed: "+RedactContent(err.Error(), nil), true)
		return
	}
	if staged.restart {
		answer = w.restartForModel(ctx, staged.own.provider, staged.restartTarget)
	}
	w.setOutput(stays+answer, false)
}
