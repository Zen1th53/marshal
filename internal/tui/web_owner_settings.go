package tui

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// settingPinKey is the Web Board's action that keeps a setting's value in use,
// so that Marshal does not change it. Its value is the row to pin.
const settingPinKey = "setting-pin"

// webOwnerSettingCapabilities are the actions that are the owner's alone
// and are not project settings. They are bound to the project's settings
// revision, like every other change from the page.
func (w *Workspace) webOwnerSettingCapabilities(revision int64) []webboard.SettingCapability {
	action := func(key string, values []string) webboard.SettingCapability {
		return webboard.SettingCapability{Op: "settings/set", Target: webboard.Target{Kind: "setting", ID: key}, Revision: revision, Values: values}
	}
	out := []webboard.SettingCapability{action(settingPinKey, pinnableRows()), action(settingscatalog.ClaudeChatServicesKey, []string{"on", "off"})}
	for _, key := range settingscatalog.AdapterKeys() {
		out = append(out, action(key, settingscatalog.AdapterValues(key)))
	}
	for _, provider := range []string{"claude", "codex"} {
		if key := provider + adapterVersionRow; len(w.adapterChoices(key)) > 0 {
			out = append(out, action(key, w.adapterChoices(key)))
		}
	}
	if homes := settingscatalog.CodexHomeLabels(); len(homes) > 1 {
		account := action(settingscatalog.CodexHomeKey, append([]string{settingscatalog.CodexHomeStart}, homes...))
		account.Warning = "New Codex work uses the account you choose. Work and chats already running keep theirs."
		out = append(out, account)
	}
	// The environment of the launch outranks the saved choice.
	if os.Getenv("MARSHAL_NO_USAGE_PROBES") == "" {
		out = append(out, action(settingscatalog.ReadClaudeLimitsKey, []string{"on", "off"}))
	}
	return out
}

// pinnedKeys are the settings behind a row of the page that Marshal may choose
// by itself. A model and its effort are one row there.
func pinnedKeys(row string) []string {
	keys := []string{row}
	if row == settingscatalog.MarshalChoiceKey {
		keys = []string{settingscatalog.MarshalModelKey, settingscatalog.MarshalEffortKey}
	} else if provider := settingscatalog.WorkerChoiceProvider(row); provider != "" {
		keys = []string{provider + "-worker-model", provider + "-worker-effort"}
	}
	return slices.DeleteFunc(keys, func(key string) bool {
		r, ok := settingscatalog.Registered(key)
		return !ok || r.Key != key || r.Place != settingscatalog.PlaceProject || !r.Policy.Decider.Automatic()
	})
}

// pinRow is the row that holds a setting: a model and its effort share one.
func pinRow(key string) string {
	if marshalOwnKey(key) {
		return settingscatalog.MarshalChoiceKey
	}
	if settingscatalog.IsWorkerDefaultKey(key) {
		provider, _, _ := strings.Cut(key, "-worker-")
		return settingscatalog.WorkerChoiceKey(provider)
	}
	return key
}

func pinnableRows() []string {
	rows := []string{}
	for _, r := range settingscatalog.Registry() {
		row := pinRow(r.Key)
		if len(pinnedKeys(row)) > 0 && !slices.Contains(rows, row) {
			rows = append(rows, row)
		}
	}
	return rows
}

// webOwnerSetting applies one of those actions. The request is journaled like
// the Marshal's own model: started inside the commit, finished with its receipt.
func (w *Workspace) webOwnerSetting(a webboard.Action, i store.WebIntent) webboard.Result {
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
	ctx := w.workers.context()
	var text string
	var err error
	if i.Key == settingPinKey {
		text, err = "Pinned. Marshal will not change this setting.", pinSetting(ctx, st, i)
	} else if provider := adapterVersionProvider(i.Key); provider != "" {
		text, err = w.actOnAdapter(ctx, provider, i.Value)
	} else {
		text, err = w.applyUserSettingContext(ctx, i.Key, i.Value, "owner")
	}
	receipt := store.WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Revision: i.Revision, Effects: []string{i.Key}, Result: text}
	result = webboard.Result{Status: "done", Text: text}
	if err != nil {
		start := "Not saved: "
		if adapterVersionProvider(i.Key) != "" {
			start = "Not done: " // an action, not a value
		}
		text = start + strings.TrimSuffix(RedactContent(err.Error(), nil), ".") + "."
		receipt.Status, receipt.Code, receipt.Effects, receipt.Result = "refused", "refused", []string{}, text
		result = refused(text)
	}
	_ = st.FinishWebRequest(context.Background(), i, receipt)
	w.rereadSettingRows() // neither action changes the revision
	return result
}

func pinSetting(ctx context.Context, st *store.Store, i store.WebIntent) error {
	keys := pinnedKeys(i.Value)
	if len(keys) == 0 {
		return errors.New("Marshal never changes this setting by itself")
	}
	return pinKeys(ctx, st, i.ProjectID, "owner", keys, i.Revision)
}

func pinKeys(ctx context.Context, st *store.Store, projectID, actor string, keys []string, revision int64) error {
	err := app.PinSettings(ctx, st, projectID, actor, keys, revision)
	if errors.Is(err, model.ErrConflict) {
		return errors.New("the settings changed meanwhile, or their history cannot be read. Check the value and try again")
	}
	return err
}

// settingPinValue in place of a value keeps the value in use.
const settingPinValue = "pin"

// pinCommandKeys are the settings that /marshal settings <key> pin keeps, nil
// when the arguments are another command.
func pinCommandKeys(args []string) []string {
	if len(args) != 2 || !strings.EqualFold(args[1], settingPinValue) {
		return nil
	}
	return pinnedKeys(pinRow(settingscatalog.Canonical(args[0])))
}

// pinSettingCommand is the terminal's way to pin, with the Web Board's rules.
func (w *Workspace) pinSettingCommand(ctx context.Context, keys []string, actor string) (string, error) {
	if w.runtime == nil || w.runtime.Marshal() == nil {
		return "", errors.New("no project is open; reopen MARSHAL in an initialized project")
	}
	service := w.runtime.Marshal()
	record, err := service.Store.GetMarshalSettings(ctx, service.ProjectID)
	if err != nil {
		return "", err
	}
	if err := pinKeys(ctx, service.Store, service.ProjectID, actor, keys, record.Revision); err != nil {
		return "", err
	}
	w.rereadSettingRows()
	what := "this setting"
	if len(keys) > 1 {
		what = "these settings"
	}
	return "Pinned: " + strings.Join(keys, " and ") + ". Marshal will not change " + what + ".", nil
}

// rereadSettingRows reads the rows of the settings again for the next frame: a
// pin does not change the revision they are cached under.
func (w *Workspace) rereadSettingRows() {
	w.v2m.mu.Lock()
	w.v2m.key = ""
	w.v2m.mu.Unlock()
	w.requestRepaint()
}
