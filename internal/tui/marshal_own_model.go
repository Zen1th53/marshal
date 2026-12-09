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
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/worker"
)

// The Marshal's own model and effort: an owner setting (marshal-model,
// marshal-effort) for the Marshal chat, the planner. It is not the workers'
// model. One resolver (marshalOwn) answers what the owner chose and which
// default applies without a choice; /marshal settings, the m picker and the
// chat launch all read it, so what the Board shows is what the chat starts
// with. The choice is made for the provider that is the Marshal, is checked
// against what that provider's installed CLI offers, and applies to the next
// start of the Marshal chat.

// marshalOwn is the Marshal's own model and effort on one provider.
type marshalOwn struct {
	provider string // claude, codex, agy or opencode
	name     string
	// notApplicable says why this provider takes no such choice; "" when
	// it does.
	notApplicable string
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

// marshalOwnChoice is the owner's model and effort for the Marshal chat on
// provider, "" where none was chosen for it.
func (w *Workspace) marshalOwnChoice(ctx context.Context, provider string) (modelName, effort string) {
	if w == nil {
		return "", ""
	}
	w.mu.RLock()
	st, projectID := w.store, w.settingsProjectLocked()
	w.mu.RUnlock()
	if st == nil {
		return "", ""
	}
	rec, err := st.GetMarshalSettings(ctx, projectID)
	if err != nil {
		return "", ""
	}
	return rec.Value.MarshalChatChoice(marshalOwnProvider(provider))
}

// marshalOwn resolves the Marshal's own model and effort on provider.
func (w *Workspace) marshalOwn(ctx context.Context, provider string) marshalOwn {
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
	o.model, o.effort = w.marshalOwnChoice(ctx, id)
	var pref model.ExecutionModelPreference
	if w != nil && w.runtime != nil {
		if id == "claude" {
			pref, _ = w.runtime.ClaudeModelPreference(ctx)
		} else {
			pref, _ = w.runtime.CodexModelPreference(ctx)
		}
	}
	o.prefModel = strings.TrimSpace(pref.Model)
	o.modelDefault = o.name + "'s own default"
	if o.prefModel != "" {
		o.modelDefault = o.prefModel + " (chosen with /model select " + id + ")"
	}
	o.effortDefault = o.name + "'s own default"
	if id == "codex" {
		// marshalChatEffortArgs: the Codex Marshal plans at high effort
		// unless /effort chose another.
		o.effortDefault = "high (MARSHAL's default for the Marshal chat)"
		if pref.Effort != "" {
			o.effortDefault = pref.Effort + " (chosen with /effort)"
		}
	}
	return o
}

func (o marshalOwn) text(choice, def string) string {
	if o.notApplicable != "" {
		return "not applicable (" + o.notApplicable + ")"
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
	// models are the selectors the CLI names.
	models []string
	// fullNames is the prefix of the full model names the CLI also takes
	// ("claude-"); "" when models is the whole list.
	fullNames string
	// efforts are the efforts per model; the "" entry holds for any model.
	efforts map[string][]string
	// def is the model the CLI would use itself, when it says.
	def string
}

func (o marshalOffer) offersModel(name string) bool {
	if slices.Contains(o.models, name) {
		return true
	}
	return o.fullNames != "" && strings.HasPrefix(name, o.fullNames) && len(name) > len(o.fullNames)
}

func (o marshalOffer) allowedModels() string {
	allowed := strings.Join(o.models, ", ")
	if o.fullNames == "" {
		return allowed
	}
	if allowed != "" {
		allowed += ", or "
	}
	return allowed + "a full model name starting with " + o.fullNames
}

// effortsFor are the efforts offered for modelName, or for the CLI's own
// default model when modelName is "".
func (o marshalOffer) effortsFor(modelName string) []string {
	if e := o.efforts[firstNonEmpty(modelName, o.def)]; len(e) > 0 {
		return e
	}
	return o.efforts[""]
}

const marshalOfferTimeout = 20 * time.Second

// marshalModelOffer asks provider's installed CLI which models and efforts
// it offers. It starts no session: Claude Code is read from its --help (the
// aliases and effort levels it names), Codex from its model catalog. Tests
// replace it.
var marshalModelOffer = func(ctx context.Context, provider string) (marshalOffer, error) {
	binary, err := project.FindBinary(provider)
	if err != nil {
		return marshalOffer{}, fmt.Errorf("%s is not installed", marshalDisplayName(provider))
	}
	ctx, cancel := context.WithTimeout(ctx, marshalOfferTimeout)
	defer cancel()
	runner := worker.New(marshalOfferTimeout, 2*time.Second, 1<<20)
	switch provider {
	case "claude":
		aliases, efforts, err := claude.HelpModels(ctx, binary, runner)
		if err != nil {
			return marshalOffer{}, err
		}
		return marshalOffer{models: aliases, fullNames: "claude-", efforts: map[string][]string{"": efforts}}, nil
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
	return marshalOffer{}, fmt.Errorf("%s lists no models for the Marshal", marshalDisplayName(provider))
}

// marshalOwnApplies is the sentence every change ends with.
const marshalOwnApplies = "This applies to the next start of the Marshal chat; a chat that is running keeps what it started with."

// saveMarshalOwn records the owner's model and effort for the Marshal chat
// on provider. A nil value is left as it is and "" returns to the default.
// A value the provider's CLI does not offer is refused with the values it
// does offer, and nothing is saved; so is every value when the CLI cannot
// be asked. offer is what the caller already read, or nil to ask now.
func (w *Workspace) saveMarshalOwn(ctx context.Context, provider string, modelName, effort *string, offer *marshalOffer) (string, error) {
	if w.runtime == nil || w.runtime.Marshal() == nil {
		return "", errors.New("no project is open; reopen MARSHAL in an initialized project")
	}
	service := w.runtime.Marshal()
	record, err := service.Store.GetMarshalSettings(ctx, service.ProjectID)
	if err != nil {
		return "", err
	}
	own := w.marshalOwn(ctx, provider)
	wantsValue := (modelName != nil && *modelName != "") || (effort != nil && *effort != "")
	if own.notApplicable != "" {
		if wantsValue {
			return "", fmt.Errorf("the Marshal's own model and effort are not applicable: %s", own.notApplicable)
		}
		return "Nothing to reset: the Marshal's own model and effort are not applicable (" + own.notApplicable + ").", nil
	}
	if !wantsValue && record.Value.MarshalModelProvider != own.provider {
		return fmt.Sprintf("Nothing to reset: no model or effort is chosen for the Marshal on %s. Model: %s · effort: %s.", own.name, own.modelText(), own.effortText()), nil
	}
	if wantsValue && offer == nil {
		asked, err := marshalModelOffer(ctx, own.provider)
		if err != nil {
			return "", fmt.Errorf("%s could not say which models and efforts it offers, so nothing was changed: %v", own.name, err)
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
				return "", fmt.Errorf("%s listed no models, so model %q could not be checked and nothing was changed", own.name, *modelName)
			}
			return "", fmt.Errorf("%s does not offer model %q; allowed: %s", own.name, *modelName, allowed)
		}
		if next, err = settingscatalog.Apply(next, settingscatalog.MarshalModelKey, *modelName); err != nil {
			return "", err
		}
	}
	effortModel := firstNonEmpty(next.MarshalModel, own.prefModel)
	switch {
	case effort != nil:
		if *effort != "" {
			allowed := offer.effortsFor(effortModel)
			if len(allowed) == 0 {
				return "", fmt.Errorf("%s lists no effort levels, so effort %q could not be checked and nothing was changed", own.name, *effort)
			}
			if !slices.Contains(allowed, *effort) {
				return "", fmt.Errorf("%s does not offer effort %q; allowed: %s", own.name, *effort, strings.Join(allowed, ", "))
			}
		}
		if next, err = settingscatalog.Apply(next, settingscatalog.MarshalEffortKey, *effort); err != nil {
			return "", err
		}
	case next.MarshalEffort != "" && modelName != nil && *modelName != "":
		// An effort chosen for the previous model is kept only when the
		// new model offers it too.
		if allowed := offer.effortsFor(effortModel); len(allowed) > 0 && !slices.Contains(allowed, next.MarshalEffort) {
			note = fmt.Sprintf(" Effort %s is not offered for this model, so the effort returns to the default.", next.MarshalEffort)
			if next, err = settingscatalog.Apply(next, settingscatalog.MarshalEffortKey, ""); err != nil {
				return "", err
			}
		}
	}
	if next.MarshalModel != record.Value.MarshalModel || next.MarshalEffort != record.Value.MarshalEffort || next.MarshalModelProvider != record.Value.MarshalModelProvider {
		revision, changes, err := service.Store.CommitMarshalSettings(ctx, service.ProjectID, next, record.Revision, "owner")
		if err != nil {
			return "", err
		}
		for _, change := range changes {
			if change.Revision == revision {
				w.publishSettingChange(change)
			}
		}
	}
	own = w.marshalOwn(ctx, provider)
	return fmt.Sprintf("The Marshal on %s: model %s · effort %s.%s %s", own.name, own.modelText(), own.effortText(), note, marshalOwnApplies), nil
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
			if offer, err := marshalModelOffer(ctx, own.provider); err != nil {
				allowed = "unknown (" + own.name + " could not say: " + err.Error() + ")"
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
// or the default that applies by name, or that it is not applicable.
func (w *Workspace) describeMarshalOwnRows(ctx context.Context, view *settingscatalog.Snapshot) {
	own := w.marshalOwn(ctx, w.currentMarshalProvider())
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
		r.Value, r.Effective, r.Next = text, text, text
		switch {
		case own.notApplicable != "":
			r.Source = "not applicable"
		case choice != "":
			r.Source = "owner choice for " + own.name
		default:
			r.Source = "no choice for " + own.name
		}
	}
}

// pickerOwn is the m picker's part for the Marshal's own model and effort:
// what is saved, what the owner staged with o and e, and the provider's
// offer, read the first time o or e is pressed. Enter on the current
// Marshal saves the staged values; Esc drops them. It is guarded by the
// picker's lock.
type pickerOwn struct {
	own           marshalOwn
	model, effort string
	offer         marshalOffer
	asked         bool
	note          string
}

func (w *Workspace) newPickerOwn(ctx context.Context) *pickerOwn {
	own := w.marshalOwn(ctx, w.currentMarshalProvider())
	return &pickerOwn{own: own, model: own.model, effort: own.effort}
}

func (p pickerOwn) changed() bool {
	return p.model != p.own.model || p.effort != p.own.effort
}

// lines are the overlay's lines under the provider rows.
func (p pickerOwn) lines() []string {
	if p.own.notApplicable != "" {
		return []string{"", "The Marshal's own model and effort: not applicable", "  (" + p.own.notApplicable + ")"}
	}
	shown := func(staged, saved, def string) string {
		text := "default: " + def
		if staged != "" {
			text = staged
		}
		if staged != saved {
			text += "  (Enter saves)"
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
	ask := p != nil && p.own.notApplicable == "" && !p.asked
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
		offer, err = marshalModelOffer(ctx, provider)
	}
	w.marshalPicker.mu.Lock()
	if w.marshalPicker.cfg.own != p || p.own.notApplicable != "" {
		w.marshalPicker.mu.Unlock()
		return
	}
	if ask && !p.asked {
		p.asked, p.offer = true, offer
		if err != nil {
			p.offer = marshalOffer{}
			p.note = p.own.name + " could not say what it offers: " + err.Error()
		}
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
		w.setOutput(stays+"Its model and effort were not changed: "+err.Error(), false)
		return
	}
	w.setOutput(stays+answer, false)
}
