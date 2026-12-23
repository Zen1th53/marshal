package webboard

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

func consoleHarness(t *testing.T, writable bool) (settingsHarness, string, *atomic.Uint64) {
	t.Helper()
	h, path, rev, _ := consoleHarnessAt(t, writable, filepath.Join(t.TempDir(), "settings.db"), filepath.Join(t.TempDir(), "preferences.json"))
	return h, path, rev
}

func consoleHarnessAt(t *testing.T, writable bool, dbPath, path string) (settingsHarness, string, *atomic.Uint64, *atomic.Pointer[store.Store]) {
	t.Helper()
	if _, err := settingscatalog.ApplyPreference(path, "notifications", "off", "owner", 0); err != nil {
		t.Fatal(err)
	}
	st := settingsStoreAt(t, dbPath)
	current := new(atomic.Pointer[store.Store])
	current.Store(st)
	s, _, _ := startActing(t, vm.Board{})
	s.sink = nil
	if writable {
		s.sink = func(_ context.Context, a Action) Result {
			return a.Commit(func() Result {
				st, i := current.Load(), *a.Command
				if i.Op == "task/stop" {
					r := store.WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "stopped"}
					if st.StartWebRequest(t.Context(), i, i.AttemptID) != nil || st.FinishWebRequest(t.Context(), i, r) != nil {
						return Result{Status: "refused"}
					}
					return Result{Status: "done"}
				}
				return ApplyConsoleEdit(st, path, i)
			})
		}
	}
	rev := new(atomic.Uint64)
	err := s.ConfigureSettings(SettingsConfig{Store: st, CurrentStore: current.Load, Revision: rev.Load, Source: func() SettingsState {
		state := SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{}}
		state.EnableConsole(path, 0)
		return state
	}})
	if err != nil {
		t.Fatal(err)
	}
	return settingsHarness{s, st}, path, rev, current
}

func consoleCommand(t *testing.T, state *SettingsState) actRequest {
	t.Helper()
	cap := state.Capabilities[0]
	pref := state.Console.Preference
	pref.Advanced = true
	pref.Layout = append([]settingscatalog.StatusSegment(nil), pref.Layout...)
	pref.Layout[0], pref.Layout[10] = pref.Layout[10], pref.Layout[0]
	pref.Layout[10].Enabled = false
	value, err := json.Marshal(map[string]any{"revision": state.Console.Revision, "preference": pref})
	if err != nil {
		t.Fatal(err)
	}
	return actRequest{Action: "cmd", Token: cap.Token, Command: Command{RequestID: "00112233445566778899aabbccddeeff", ProjectID: state.ProjectID, Op: cap.Op, Target: cap.Target, Revision: cap.Revision, Payload: SettingPayload{Key: settingscatalog.ConsolePreferenceKey, Value: string(value)}}}
}

func TestConsoleSettingsRoundTrip(t *testing.T) {
	h, path, _ := consoleHarness(t, true)
	state := boardFrame(t, h.s).SettingsActions
	c := state.Console
	if c == nil || c.Revision != 1 || !reflect.DeepEqual(c.Preference, settingscatalog.DefaultConsolePreference()) || !reflect.DeepEqual(c.Labels, vm.StatusLabels()) || !reflect.DeepEqual(c.DropOrder, vm.StatusDropOrder()) || len(c.Presets) != 4 || !c.Presets[0].Suggested || !reflect.DeepEqual(c.Presets[2].Layout, vm.StatusPresets()[2].Layout) {
		t.Fatal(c)
	}
	raw, _ := json.Marshal(state)
	for _, private := range []string{path, "notifications", "changes"} {
		if bytes.Contains(raw, []byte(private)) {
			t.Fatalf("unexpected field %q", private)
		}
	}
	req := h.preview(t, consoleCommand(t, state))
	origin := "http://" + h.s.addr
	changed := req
	changed.Payload.Value = strings.Replace(req.Payload.Value, `"advanced":true`, `"advanced":false`, 1)
	if w := h.send(changed, origin); w.Code != 409 {
		t.Fatal(w.Code)
	}
	for range 2 {
		w := h.send(req, origin)
		var receipt store.WebReceipt
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &receipt) != nil || receipt.Status != "applied" || receipt.Revision != 2 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	saved, err := settingscatalog.ReadPreferences(path)
	if err != nil || saved.Revision != 2 || saved.Values["notifications"] != "off" || len(saved.Changes) != 2 || saved.Changes[1].Actor != "owner" {
		t.Fatal(saved, err)
	}
	want, _, _ := parseConsoleEdit(req.Payload.Value)
	got := boardFrame(t, h.s).SettingsActions.Console
	if got.Revision != 2 || !reflect.DeepEqual(got.Preference, want) {
		t.Fatal(got)
	}
	project, err := h.st.GetMarshalSettings(t.Context(), "project")
	if err != nil || project.Revision != 0 {
		t.Fatal(project, err)
	}
}

func TestConsoleSettingsMalformedAndDenied(t *testing.T) {
	h, path, _ := consoleHarness(t, true)
	req := consoleCommand(t, h.s.settingsForFrame())
	req.Preview = true
	origin := "http://" + h.s.addr
	for _, value := range []string{"{}", req.Payload.Value + "{}", strings.Replace(req.Payload.Value, `"advanced":true`, `"advanced":null`, 1), strings.Replace(req.Payload.Value, `"time"`, `"mode"`, 1)} {
		bad := req
		bad.Payload.Value = value
		if w := h.send(bad, origin); w.Code != 400 {
			t.Fatal(w.Code, value)
		}
	}
	denied := req
	denied.Token = ""
	if w := h.send(denied, origin); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := h.send(req, "https://other.invalid"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	ro, _, _ := consoleHarness(t, false)
	if state := ro.s.settingsForFrame(); state.Console == nil || len(state.Capabilities) != 0 {
		t.Fatal(state)
	}
	if w := ro.send(req, "http://"+ro.s.addr); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if p, err := settingscatalog.ReadPreferences(path); err != nil || p.Revision != 1 {
		t.Fatal(p, err)
	}
	if err := os.WriteFile(path, []byte(`{"values":{"console-display":"{}"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if state := h.s.settingsForFrame(); state.Console != nil || len(state.Capabilities) != 0 {
		t.Fatal(state)
	}
}

func TestConsoleSettingsCachedFramesAndLiveAdmission(t *testing.T) {
	h, path, rev := consoleHarness(t, true)
	req := h.preview(t, consoleCommand(t, h.s.settingsForFrame()))
	frame := uint64(3)
	first := h.s.frameSettings(&frame)
	if _, err := settingscatalog.ApplyPreference(path, "notifications", "on", "owner", 1); err != nil {
		t.Fatal(err)
	}
	rev.Add(1)
	if cached := h.s.frameSettings(&frame); cached.Console != first.Console || cached.Console.Revision != 1 {
		t.Fatal("passive repaint missed cache")
	}
	if w := h.send(req, "http://"+h.s.addr); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	frame++
	next := h.s.frameSettings(&frame)
	if next.Console.Revision != 2 || next.Capabilities[0].Token == first.Capabilities[0].Token {
		t.Fatal("stale snapshot or capability")
	}
	if p, err := settingscatalog.ReadPreferences(path); err != nil || p.Revision != 2 || p.Values[settingscatalog.ConsolePreferenceKey] != "" {
		t.Fatal(p, err)
	}
}

// Keep the Console wire dispositions with the editor contract until the
// page consumes these fields. The frame test checks each entry is on wire.
func init() {
	retained["SettingsState.console"] = "shared display snapshot for the Console editor"
	retained["ConsoleSettings.preference"] = "versioned Advanced switch and complete segment order including disabled rows"
	retained["ConsoleSettings.presets"] = "ordered preview layouts for the status editor"
	retained["consolePreset.suggested"] = "marks the suggested layout independently of the saved selection"
	retained["ConsoleSettings.dropOrder"] = "width filtering must preserve the saved editor order"
}

func TestConsoleSettingsStaleAtClaim(t *testing.T) {
	h, path, _ := consoleHarness(t, true)
	req := h.preview(t, consoleCommand(t, h.s.settingsForFrame()))
	advanced := make(chan error, 1)
	h.s.sink = func(ctx context.Context, a Action) Result {
		return a.Commit(func() Result {
			// Commit has already read the dispatch snapshot.
			rec, err := h.st.GetMarshalSettings(ctx, req.ProjectID)
			if err == nil {
				rec.Value.ReworkLimit = 5
				_, err = h.st.SetMarshalSettings(ctx, req.ProjectID, rec.Value, 0)
			}
			advanced <- err
			return ApplyConsoleEdit(h.st, path, *a.Command)
		})
	}
	w := h.send(req, "http://"+h.s.addr)
	var r store.WebReceipt
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Status != "refused" {
		t.Fatal(w.Code, w.Body.String())
	}
	select {
	case err := <-advanced:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("dispatch did not reach claim")
	}
	if p, err := settingscatalog.ReadPreferences(path); err != nil || p.Revision != 1 || len(p.Changes) != 1 {
		t.Fatal(p, err)
	}
}

func TestConsoleSettingsReceiptRecovery(t *testing.T) {
	t.Run("same store", func(t *testing.T) { checkConsoleReceiptRecovery(t, false) })
	t.Run("replacement store", func(t *testing.T) { checkConsoleReceiptRecovery(t, true) })
}

func checkConsoleReceiptRecovery(t *testing.T, replace bool) {
	dbPath := filepath.Join(t.TempDir(), "settings.db")
	h, path, _, current := consoleHarnessAt(t, true, dbPath, filepath.Join(t.TempDir(), "preferences.json"))
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER fail_finish BEFORE UPDATE OF status ON web_settings_actions
		WHEN NEW.status='applied' AND json_extract(OLD.intent,'$.key')='` + settingscatalog.ConsolePreferenceKey + `' BEGIN SELECT RAISE(ABORT,'journal unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	req := h.preview(t, consoleCommand(t, h.s.settingsForFrame()))
	origin := "http://" + h.s.addr
	w := h.send(req, origin)
	var r store.WebReceipt
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Status != "applying" {
		t.Fatal(w.Code, w.Body.String())
	}
	before, err := settingscatalog.ReadPreferences(path)
	if err != nil || before.Revision != 2 || len(before.Changes) != 2 {
		t.Fatal(before, err)
	}
	if replace {
		replaceConsoleStore(t, h, current, dbPath, req.RequestID)
	}
	if _, err := db.Exec("DROP TRIGGER fail_finish"); err != nil {
		t.Fatal(err)
	}
	q := httptest.NewRequest("GET", origin+"/api/act/receipts/"+req.RequestID, nil)
	q.Header.Set("Authorization", "Bearer "+h.s.token)
	w = httptest.NewRecorder()
	h.s.Handler().ServeHTTP(w, q)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Status != "applied" || r.Revision != 2 {
		t.Fatal(w.Code, w.Body.String())
	}
	if duplicate := h.send(req, origin); duplicate.Code != 200 || duplicate.Body.String() != w.Body.String() {
		t.Fatal(duplicate.Code, duplicate.Body.String())
	}
	if after, err := settingscatalog.ReadPreferences(path); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal(after, err)
	}
	next := consoleCommand(t, h.s.settingsForFrame())
	next.RequestID = "11112233445566778899aabbccddeeff"
	w = h.send(h.preview(t, next), origin)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Status != "applied" || r.Revision != 3 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestConsoleSettingsDuplicateFields(t *testing.T) {
	h, path, _ := consoleHarness(t, true)
	req := consoleCommand(t, h.s.settingsForFrame())
	origin := "http://" + h.s.addr
	for _, preview := range []bool{true, false} {
		if !preview {
			req = h.preview(t, req)
		}
		req.Preview = preview
		for _, pair := range [][2]string{
			{`"revision":`, `"revision":0,`},
			{`"preference":`, `"preference":{"unrelated":1},`},
			{`"advanced":`, `"Advanced":false,`},
			{`"version":`, `"version":2,`},
			{`"layout":`, `"layout":[],`},
			{`"id":`, `"id":"bad",`},
			{`"enabled":`, `"enab\u006ced":false,`},
		} {
			bad := req
			bad.Payload.Value = strings.Replace(req.Payload.Value, pair[0], pair[1]+pair[0], 1)
			if w := h.send(bad, origin); w.Code != 400 {
				t.Fatal(pair, w.Code)
			}
		}
		raw, _ := json.Marshal(req)
		for _, field := range []string{`"revision":`, `"payload":`, `"value":`, `"kind":`} {
			bad := strings.Replace(string(raw), field, field+"null,"+field, 1)
			if w := h.sendRaw([]byte(bad), origin); w.Code != 400 {
				t.Fatal(field, w.Code)
			}
		}
	}
	if _, err := h.st.WebReceipt(t.Context(), req.ProjectID, "owner", req.RequestID, ""); !errors.Is(err, model.ErrNotFound) {
		t.Fatal("unexpected journal entry", err)
	}
	if p, err := settingscatalog.ReadPreferences(path); err != nil || p.Revision != 1 || len(p.Changes) != 1 {
		t.Fatal(p, err)
	}
}

func TestConsoleSettingsQueuedRefusalRecovery(t *testing.T) {
	t.Run("same store", func(t *testing.T) { checkConsoleQueuedRefusalRecovery(t, false) })
	t.Run("replacement store", func(t *testing.T) { checkConsoleQueuedRefusalRecovery(t, true) })
}

func checkConsoleQueuedRefusalRecovery(t *testing.T, replace bool) {
	dbPath := filepath.Join(t.TempDir(), "settings.db")
	h, path, _, current := consoleHarnessAt(t, true, dbPath, filepath.Join(t.TempDir(), "preferences.json"))
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Admission succeeds, then both claim and refusal fail until recovery.
	if _, err := db.Exec(`CREATE TRIGGER fail_queued BEFORE UPDATE OF status ON web_settings_actions
		WHEN OLD.status='queued' AND json_extract(OLD.intent,'$.key')='` + settingscatalog.ConsolePreferenceKey + `' BEGIN SELECT RAISE(ABORT,'journal unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	req := h.preview(t, consoleCommand(t, h.s.settingsForFrame()))
	origin := "http://" + h.s.addr
	w := h.send(req, origin)
	var r store.WebReceipt
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Status != "queued" {
		t.Fatal(w.Code, w.Body.String())
	}
	if replace {
		replaceConsoleStore(t, h, current, dbPath, req.RequestID)
	}
	if _, err := db.Exec("DROP TRIGGER fail_queued"); err != nil {
		t.Fatal(err)
	}
	q := httptest.NewRequest("GET", origin+"/api/act/receipts/"+req.RequestID, nil)
	q.Header.Set("Authorization", "Bearer "+h.s.token)
	w = httptest.NewRecorder()
	h.s.Handler().ServeHTTP(w, q)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Status != "refused" || r.Code != "writer_refused" {
		t.Fatal(w.Code, w.Body.String())
	}
	if duplicate := h.send(req, origin); duplicate.Code != 200 || duplicate.Body.String() != w.Body.String() {
		t.Fatal(duplicate.Code, duplicate.Body.String())
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("refusal changed preferences", err)
	}
	next := consoleCommand(t, h.s.settingsForFrame())
	next.RequestID = "11112233445566778899aabbccddeeff"
	w = h.send(h.preview(t, next), origin)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Status != "applied" || r.Revision != 2 {
		t.Fatal(w.Code, w.Body.String())
	}
}

// Keep the Board session and the failing trigger across a runtime reopen.
// The first failed recovery must leave the previous outcomes available.
func replaceConsoleStore(t *testing.T, h settingsHarness, current *atomic.Pointer[store.Store], dbPath, id string) {
	t.Helper()
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := settingsStoreAt(t, dbPath)
	unlock := h.s.LockSettingsTarget()
	current.Store(reopened)
	unlock()
	q := httptest.NewRequest("GET", "http://"+h.s.addr+"/api/act/receipts/"+id, nil)
	q.Header.Set("Authorization", "Bearer "+h.s.token)
	w := httptest.NewRecorder()
	h.s.Handler().ServeHTTP(w, q)
	if w.Code != 503 {
		t.Fatal(w.Code, w.Body.String())
	}

	// While the Console trigger still fails, a signed Stop for a specific
	// attempt must dispatch, persist its own receipt and deduplicate.
	req := signedConsoleTestStop(h, h.s.settings.Load().readState(t.Context()))
	origin := "http://" + h.s.addr
	result := h.send(req, origin)
	var receipt store.WebReceipt
	if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &receipt) != nil || receipt.Code != "stopped" {
		t.Fatal(result.Code, result.Body.String())
	}
	poll := httptest.NewRequest("GET", origin+"/api/act/receipts/"+req.RequestID, nil)
	poll.Header.Set("Authorization", "Bearer "+h.s.token)
	got := httptest.NewRecorder()
	h.s.Handler().ServeHTTP(got, poll)
	if got.Code != 200 || got.Body.String() != result.Body.String() {
		t.Fatal(got.Code, got.Body.String())
	}
	if dup := h.send(req, origin); dup.Code != 200 || dup.Body.String() != result.Body.String() {
		t.Fatal(dup.Code, dup.Body.String())
	}
}

func TestConsoleSettingsOrphanedJournal(t *testing.T) {
	for _, state := range []string{"queued", "applying"} {
		t.Run(state, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "settings.db")
			st := settingsStoreAt(t, path)
			c := SettingsConfig{Store: st, Session: "session"}
			i := store.WebIntent{ProjectID: "project", Owner: "owner", Session: c.Session, Digest: "digest",
				RequestID: "00112233445566778899aabbccddeeff", Op: "settings/set", Key: settingscatalog.ConsolePreferenceKey}
			if _, err := c.journal(ctx, i.ProjectID); err != nil {
				t.Fatal(err)
			}
			other := i
			other.RequestID, other.Key = "11112233445566778899aabbccddeeff", "rework-limit"
			for _, request := range []store.WebIntent{i, other} {
				if _, err := st.AdmitWebSetting(ctx, request); err != nil {
					t.Fatal(err)
				}
				if state == "applying" {
					if err := st.StartWebRequest(ctx, request, request.Key); err != nil {
						t.Fatal(err)
					}
				}
			}
			check := func(request store.WebIntent, want string) {
				t.Helper()
				journal, err := c.journal(ctx, request.ProjectID)
				if err != nil {
					t.Fatal(err)
				}
				if err := c.recoverConsole(ctx, request.ProjectID, request.RequestID); err != nil {
					t.Fatal(err)
				}
				got, err := journal.WebReceipt(ctx, request.ProjectID, request.Owner, request.RequestID, request.Digest)
				if err != nil || got.Status != want {
					t.Fatal(got, err)
				}
			}
			// Visiting another project and polling must leave live work alone.
			if _, err := c.journal(ctx, "other"); err != nil {
				t.Fatal(err)
			}
			check(i, state)
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			c.Store = settingsStoreAt(t, path)
			want := "refused"
			if state == "applying" {
				want = "interrupted"
			}
			check(i, want)
			check(other, state)
			if err := c.Store.StartWebRequest(ctx, i, i.Key); !errors.Is(err, model.ErrConflict) {
				t.Fatal("stale claim", err)
			}
			i.RequestID = "22222233445566778899aabbccddeeff"
			if _, err := c.Store.AdmitWebSetting(ctx, i); err != nil {
				t.Fatal(err)
			}
			check(i, "queued")
		})
	}
}

func TestConsoleSettingsReplacementBeforeClaim(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "settings.db")
	h, path, _, current := consoleHarnessAt(t, true, dbPath, filepath.Join(t.TempDir(), "preferences.json"))
	next := settingsStoreAt(t, dbPath)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := h.s.sink
	h.s.sink = func(ctx context.Context, a Action) Result {
		unlock := h.s.LockSettingsTarget()
		current.Store(next)
		unlock()
		return dispatch(ctx, a)
	}
	req := h.preview(t, consoleCommand(t, h.s.settingsForFrame()))
	w := h.send(req, "http://"+h.s.addr)
	var r store.WebReceipt
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Status != "refused" || r.Code != "authority_changed" {
		t.Fatal(w.Code, w.Body.String())
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("stale dispatch changed preferences", err)
	}
}

func TestConsoleSettingsTrailingWhitespace(t *testing.T) {
	h, path, _ := consoleHarness(t, true)
	req := consoleCommand(t, h.s.settingsForFrame())
	origin := "http://" + h.s.addr
	req.Payload.Value += " \r\n\t"
	for _, preview := range []bool{true, false} {
		if !preview {
			req = h.preview(t, req)
		}
		req.Preview = preview
		for _, suffix := range []string{"\u00a0", "\v"} {
			bad := req
			bad.Payload.Value += suffix
			if w := h.send(bad, origin); w.Code != 400 {
				t.Fatalf("preview=%v suffix=%q: %d %s", preview, suffix, w.Code, w.Body.String())
			}
		}
	}
	if _, err := h.st.WebReceipt(t.Context(), req.ProjectID, "owner", req.RequestID, ""); !errors.Is(err, model.ErrNotFound) {
		t.Fatal("unexpected journal entry", err)
	}
	if p, err := settingscatalog.ReadPreferences(path); err != nil || p.Revision != 1 || len(p.Changes) != 1 {
		t.Fatal(p, err)
	}
}

func TestConsoleSettingsAdmissionSharesRecoveryWait(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "settings.db")
	h, path, _, _ := consoleHarnessAt(t, true, dbPath, filepath.Join(t.TempDir(), "preferences.json"))
	ctx := t.Context()
	// Observe entry into the journal under actMu, then the next command's
	// authority read after actMu is released, with the writer still held.
	var watchJournal, watchStop atomic.Bool
	entered, stopRead := make(chan struct{}), make(chan struct{})
	current := func() *store.Store {
		if watchJournal.Swap(false) {
			close(entered)
		}
		return h.st
	}
	source := func() SettingsState {
		if watchStop.Swap(false) {
			close(stopRead)
		}
		state := SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{}}
		state.EnableConsole(path, 1)
		return state
	}
	if err := h.s.ConfigureSettings(SettingsConfig{Store: h.st, CurrentStore: current, Source: source}); err != nil {
		t.Fatal(err)
	}
	origin := "http://" + h.s.addr
	req := h.preview(t, consoleCommand(t, h.s.settingsForFrame()))
	// Two admitted revisions can both need repair if their outcomes
	// arrive after the second admission.
	first := store.WebIntent{ProjectID: "project", Owner: "owner", Session: h.s.settings.Load().Session,
		RequestID: "11112233445566778899aabbccddeeff", Digest: "first", Op: "settings/set",
		Key: settingscatalog.ConsolePreferenceKey, Value: req.Payload.Value, TargetKind: "setting"}
	if _, err := h.st.AdmitWebSetting(ctx, first); err != nil {
		t.Fatal(err)
	}
	rec, err := h.st.GetMarshalSettings(ctx, first.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	rec.Value.ReworkLimit = 5
	if _, err := h.st.SetMarshalSettings(ctx, first.ProjectID, rec.Value, 0); err != nil {
		t.Fatal(err)
	}
	second := first
	second.RequestID, second.Digest, second.Revision = "33332233445566778899aabbccddeeff", "second", 1
	if _, err := h.st.AdmitWebSetting(ctx, second); err != nil {
		t.Fatal(err)
	}
	failed, cancel := context.WithCancel(ctx)
	cancel()
	for _, i := range []store.WebIntent{first, second} {
		if _, err := h.st.RefuseWebSetting(failed, i, "writer_refused"); err == nil {
			t.Fatal("receipt unexpectedly persisted")
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	confirmed := make(chan *httptest.ResponseRecorder, 1)
	stop := signedConsoleTestStop(h, source())
	watchJournal.Store(true)
	go func() { confirmed <- h.send(req, origin) }()
	deadline := time.After(7 * time.Second)
	select {
	case <-entered:
	case <-deadline:
		t.Fatal("Console admission did not enter the journal")
	}
	stopped := make(chan *httptest.ResponseRecorder, 1)
	watchStop.Store(true)
	go func() { stopped <- h.send(stop, origin) }()
	select {
	case w := <-confirmed:
		if w.Code != 409 {
			t.Fatal(w.Code, w.Body.String())
		}
	case <-deadline:
		t.Fatal("pending receipts multiplied the admission wait")
	}
	select {
	case <-stopRead:
	case <-deadline:
		t.Fatal("Stop could not read authority within one writer wait")
	}
	if _, err := conn.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	select {
	case w := <-stopped:
		var r store.WebReceipt
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Code != "stopped" {
			t.Fatal(w.Code, w.Body.String())
		}
	case <-deadline:
		t.Fatal("Stop remained blocked after the writer was released")
	}
	if p, err := settingscatalog.ReadPreferences(path); err != nil || p.Revision != 1 {
		t.Fatal(p, err)
	}
	// The failed admission spent neither confirmation nor capability.
	if w := h.send(req, origin); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, i := range []store.WebIntent{first, second} {
		r, err := h.st.WebReceipt(ctx, i.ProjectID, i.Owner, i.RequestID, i.Digest)
		if err != nil || r.Code != "writer_refused" {
			t.Fatal(r, err)
		}
	}
	if p, err := settingscatalog.ReadPreferences(path); err != nil || p.Revision != 2 || len(p.Changes) != 2 {
		t.Fatal(p, err)
	}
}

func signedConsoleTestStop(h settingsHarness, state SettingsState) actRequest {
	stop := SettingCapability{Op: "task/stop", Target: Target{"task", "task"}, RunID: "run", AttemptID: "attempt"}
	state.Capabilities = []SettingCapability{stop}
	token := h.s.mintSettingsFrame(state).Capabilities[0].Token
	return actRequest{Action: "cmd", Token: token, Command: Command{
		RequestID: "22222233445566778899aabbccddeeff", ProjectID: state.ProjectID,
		Op: stop.Op, Target: stop.Target, RunID: stop.RunID, AttemptID: stop.AttemptID,
	}}
}

// Exercise the browser with the catalogue's actual verdicts, then admit
// the edit it produced through the same preview and commit as the Board.
func TestConsoleSettingsCards(t *testing.T) {
	const key = "manual-build-minutes"
	before := marshal.DefaultSettings()
	after, err := settingscatalog.Apply(before, key, "15m")
	if err != nil || after.ManualBuildMinutes != 15 {
		t.Fatalf("duration suffix refused: %v", err)
	}
	refusal := settingscatalog.Validate(before, key, "0")
	if refusal == nil {
		t.Fatal("zero timeout accepted")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	h, path, _ := consoleHarness(t, true)
	state := h.s.settingsForFrame()
	if state.Console == nil || state.Console.Preference.HideDots {
		t.Fatal("missing default backdrop")
	}
	var timeout settingscatalog.Row
	var availability []settingscatalog.Row
	for _, row := range settingscatalog.Rows(before, 0) {
		switch row.Key {
		case key:
			timeout = row
		case "worker-stall-minutes", "failover-order", "infra-failover-streak", "infra-cooldown-seconds":
			availability = append(availability, row)
		}
	}
	input, err := json.Marshal(map[string]any{
		"timeout": timeout, "reason": refusal.Error(),
		"availability": availability,
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "testdata/console-settings.cjs", "--catalogue")
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stderr = os.Stderr
	if _, err := cmd.Output(); err != nil {
		t.Fatal(err)
	}
	// The display record is not on the Settings page. Its route keeps its rules.
	display := state.Console.Preference
	display.HideDots = true
	edit, err := json.Marshal(map[string]any{"revision": state.Console.Revision, "preference": display})
	if err != nil {
		t.Fatal(err)
	}
	req := consoleCommand(t, state)
	req.Payload.Value = string(edit)
	req = h.preview(t, req)
	w := h.send(req, "http://"+h.s.addr)
	var receipt store.WebReceipt
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &receipt) != nil || receipt.Status != "applied" {
		t.Fatal("backdrop change was not applied")
	}
	want := state.Console.Preference
	want.HideDots = true
	saved, err := settingscatalog.ReadPreferences(path)
	if err != nil || saved.Values["notifications"] != "off" || saved.Revision != state.Console.Revision+1 {
		t.Fatal("unrelated preference changed or revision lost")
	}
	got, err := settingscatalog.ConsolePreferenceFor(saved)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("backdrop edit changed other display settings")
	}
	req = consoleCommand(t, h.s.settingsForFrame())
	req.RequestID = "10112233445566778899aabbccddeeff"
	req.Payload.Value = string(edit)
	req.Preview = true
	if w := h.send(req, "http://"+h.s.addr); w.Code != 409 {
		t.Fatalf("stale display revision returned %d", w.Code)
	}
}
