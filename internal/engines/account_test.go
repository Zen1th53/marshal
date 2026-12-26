package engines

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session"
)

// twoAccounts gives the user a second Codex account beside the usual one.
func twoAccounts(t *testing.T) (second string) {
	t.Helper()
	home := t.TempDir()
	second = filepath.Join(home, ".codex-2")
	for _, folder := range []string{filepath.Join(home, ".codex"), second} {
		if err := os.MkdirAll(filepath.Join(folder, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	return second
}

func of(h *Head, engine string) []Account {
	return slices.DeleteFunc(h.Accounts(), func(a Account) bool { return a.Engine != engine })
}

// Each account is asked by itself, without a session, and what is told stays its own.
func TestAccounts(t *testing.T) {
	h, _ := headWith(t, "codex", nil)
	second := twoAccounts(t)
	var last *fake
	anew(h, "codex", func(f *fake) {
		last = f
		name, used := "first@example.org", 100
		if slices.Contains(f.env, "CODEX_HOME="+second) {
			name, used = "second@example.org", 12
		}
		f.who = object{"state": "authenticated", "accounts": []object{{"label": "ChatGPT Plus", "email": name}}}
		f.pools = []object{{"poolId": "codex", "meters": []object{{"label": "5h limit", "usedPercent": used, "window": "PT5H", "resetsAt": "2099-10-06T18:00:00Z"}}},
			{"poolId": "spark", "label": "Spark", "meters": []object{{"label": "5h limit", "usedPercent": 100, "window": "PT5H"}}}}
	})
	all := of(h, "codex")
	if len(all) != 2 || !all[0].Usual || all[1].Name != "~/.codex-2" || all[1].SignIn != SignInUnknown || all[1].NoLimits == "" {
		t.Fatalf("%+v", all)
	}
	usual, failed := h.Check(context.Background(), "codex", "", nil)
	if failed != nil || usual.Email != "fir…@example.org" || usual.Plan != "ChatGPT Plus" || !usual.Full || usual.Limits[0].Resets.Year() != 2099 || len(h.WithRoom("codex", "")) != 0 {
		t.Fatalf("%+v, %+v", usual, failed)
	}
	if slices.Contains(last.methods, "session/new") || last.stops.Load() == 0 {
		t.Errorf("the check left something behind: %q", last.methods)
	}
	other, failed := h.Check(context.Background(), "codex", all[1].ID, nil)
	if failed != nil || other.Email != "sec…@example.org" || other.Full || len(other.Limits) != 2 || other.Limits[1].Name != "Spark: 5h limit" || other.Limits[1].Pool != "Spark" {
		t.Fatalf("%+v, %+v", other, failed)
	}
	if room := h.WithRoom("codex", ""); len(room) != 1 || room[0].ID != all[1].ID {
		t.Errorf("%+v", room)
	}
	if limits := h.Limits(context.Background()); len(limits) != 2 || limits[0].Used != 100 {
		t.Errorf("without a session, the limits of the usual account were expected: %+v", limits)
	}

	s, failed := h.OpenTelling(context.Background(), Order{Engine: "codex", Account: all[1].ID, Folder: t.TempDir()}, nil)
	if failed != nil || !slices.Contains(last.env, "CODEX_HOME="+second) {
		t.Fatal("the session does not use the chosen account")
	}
	if limits := h.Limits(context.Background()); len(limits) != 2 || limits[0].Used != 12 {
		t.Errorf("%+v", limits)
	}
	h.Close(s)
	if err := os.RemoveAll(second); err != nil {
		t.Fatal(err)
	}
	if _, failed = h.OpenTelling(context.Background(), Order{Engine: "codex", Account: all[1].ID, Folder: t.TempDir()}, nil); failed == nil || !failed.AccountGone {
		t.Errorf("another account was used in place of the one that is gone: %+v", failed)
	}
}

// Nothing takes the place of an account that is gone; every other one with room can be
// chosen then, the usual one too.
func TestAccountIsGone(t *testing.T) {
	h, _ := headWith(t, "codex", nil)
	second := twoAccounts(t)
	anew(h, "codex", func(*fake) {})
	id := of(h, "codex")[1].ID
	if _, failed := h.Check(t.Context(), "codex", "", nil); failed != nil {
		t.Fatal(failed.Text)
	}
	if err := os.RemoveAll(second); err != nil {
		t.Fatal(err)
	}
	if _, failed := h.OpenTelling(t.Context(), Order{Engine: "codex", Account: id, Folder: t.TempDir()}, nil); failed == nil || !failed.AccountGone || failed.Missing {
		t.Errorf("%+v", failed)
	}
	if room := h.WithRoom("codex", id); len(room) != 1 || !room[0].Usual {
		t.Errorf("%+v", room)
	}
	if room := h.WithRoom("codex", ""); len(room) != 0 {
		t.Errorf("in the place of itself: %+v", room)
	}
}

// The models of the account that is open are known by name before their list is read, and
// they are not told as those of another account.
func TestModelsOfTheOpenAccount(t *testing.T) {
	h, _ := headWith(t, "codex", nil)
	twoAccounts(t)
	anew(h, "codex", func(*fake) {})
	account := of(h, "codex")[1].ID
	if now := h.Known("codex", account); len(now.List) != 0 || now.Read {
		t.Errorf("before it was opened: %+v", now)
	}
	if _, failed := h.OpenTelling(t.Context(), Order{Engine: "codex", Account: account, Folder: t.TempDir()}, nil); failed != nil {
		t.Fatal(failed.Text)
	}
	if now := h.Known("codex", account); len(now.List) == 0 || now.List[0].Name == "" || now.Read {
		t.Errorf("open, and the list is not read: %+v", now)
	}
	if usual := h.Known("codex", ""); len(usual.List) != 0 {
		t.Errorf("told of the usual account: %+v", usual)
	}
	list, failed := h.ModelsOf(t.Context(), "codex", account)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	if now := h.Known("codex", account); !now.Read || !reflect.DeepEqual(now, list) {
		t.Errorf("%+v instead of %+v", now, list)
	}
	if now := h.Known("codex", "gone"); len(now.List) != 0 || now.Read {
		t.Errorf("an account that is not there: %+v", now)
	}
}

// One click signs in; to be signed out is an answer of a check.
func TestSignIn(t *testing.T) {
	h, _ := headWith(t, "codex", nil)
	in := false
	var last *fake
	anew(h, "codex", func(f *fake) {
		if last = f; !in {
			f.who = object{"state": "unauthenticated"}
		}
	})
	if now, failed := h.Check(context.Background(), "codex", "", nil); failed != nil || now.SignIn != SignedOut || now.Checked.IsZero() {
		t.Fatalf("%+v, %+v", now, failed)
	}
	if _, failed := h.SignIn(context.Background(), "claude", ""); failed == nil || failed.Button == nil || failed.Button.SignIn != "" {
		t.Errorf("Claude Code has no sign-in without a terminal: %+v", failed)
	}
	if !session.SignsIn("codex") {
		if _, failed := h.SignIn(context.Background(), "codex", ""); failed == nil || failed.Button == nil {
			t.Errorf("no way to sign in is shown: %+v", failed)
		}
		return
	}
	now, failed := h.SignIn(context.Background(), "codex", "")
	if failed != nil || now.SignIn != SignedIn || now.Plan != "Plus" || !slices.Contains(last.chosen, "sign-in=chat-gpt") {
		t.Errorf("%+v, %+v, %q", now, failed, last.chosen)
	}

	anew(h, "codex", func(f *fake) { f.silent, f.reached, last = "authenticate", make(chan struct{}), f })
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, failed := h.SignIn(ctx, "codex", ""); failed == nil || failed.Text != "You stopped the sign-in." || last.stops.Load() == 0 {
		t.Errorf("%+v", failed)
	}
}

// A signed-out engine and a used-up limit are told with what a click can do.
func TestWhyItFailed(t *testing.T) {
	h, f := headWith(t, "codex", nil)
	s := start(t, h, "codex")
	last := func(code int, message string, data object) Failed {
		t.Helper()
		f.mu.Lock()
		f.refuse = map[string]object{"session/prompt": {"code": code, "message": message, "data": data}}
		f.mu.Unlock()
		var e Event
		for e = range h.Send(context.Background(), s, Message{Text: "Go."}) {
		}
		return e.Failed
	}
	out := last(-32003, "Quota exceeded", object{"poolId": "codex", "resetsAt": "2099-10-06T18:00:00Z"})
	if !out.Limit.Reached || out.Limit.Engine != "codex" || out.Limit.Resets.Year() != 2099 {
		t.Errorf("%+v", out)
	}
	if a := of(h, "codex")[0]; !a.Full || a.Limits[0].Resets.Year() != 2099 {
		t.Errorf("%+v", a)
	}
	f.mu.Lock()
	f.refuse, f.play = nil, func(*fake, <-chan struct{}) object { return object{"stopReason": "end_turn"} }
	f.mu.Unlock()
	for range h.Send(context.Background(), s, Message{Text: "Go."}) {
	}
	if of(h, "codex")[0].Full {
		t.Error("an account that answers is still called full")
	}
	if out = last(-32003, "Quota exceeded", object{"poolId": "a_model"}); !out.Limit.Reached || !out.Limit.Model || of(h, "codex")[0].Full {
		t.Errorf("the limit of one model counts for the account: %+v", out)
	}
	if out = last(-32000, "Authentication required", nil); out.Button == nil || (out.Button.SignIn == "codex") != session.SignsIn("codex") || out.Limit.Reached {
		t.Errorf("%+v", out)
	}
	if out = last(-32603, "Internal error", object{"details": "bad key sk-proj-abcdefghij0123456789 given"}); strings.Contains(out.Text, "abcdef") || !strings.Contains(out.Text, "bad key") {
		t.Errorf("%+v", out)
	}

	h, f = headWith(t, "antigravity", nil)
	s = start(t, h, "antigravity")
	out = last(-32603, "Quota reached. Resets in 1h30m0s.", nil)
	if wait := time.Until(out.Limit.Resets); !out.Limit.Reached || wait < 89*time.Minute || wait > 91*time.Minute {
		t.Errorf("%+v", out)
	}
	if out = last(-32603, "RESOURCE_EXHAUSTED", nil); !out.Limit.Reached || !out.Limit.Resets.IsZero() {
		t.Errorf("%+v", out)
	}
}

// When the end of a refused reply comes, the figures are new, and none of them says that
// there is room where the engine has just refused.
func TestFiguresAtALimit(t *testing.T) {
	h, f := headWith(t, "codex", nil)
	soon, week := time.Now().Add(time.Hour).UTC().Truncate(time.Second), time.Now().Add(72*time.Hour).UTC().Truncate(time.Second)
	figures := func(five, weekly int) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.pools = []object{{"poolId": "codex", "meters": []object{
			{"label": "5h limit", "usedPercent": five, "window": "PT5H", "resetsAt": soon.Format(time.RFC3339)},
			{"label": "Weekly limit", "usedPercent": weekly, "window": "P7D", "resetsAt": week.Format(time.RFC3339)}}}}
	}
	refuse := func(resets any, quota object) {
		f.mu.Lock()
		f.refuse = map[string]object{"session/prompt": {"code": -32003, "message": "Quota exceeded", "data": object{"poolId": "codex", "resetsAt": resets}}}
		if quota != nil {
			f.refuse["quota/status"] = quota
		}
		f.mu.Unlock()
	}
	figures(42, 60)
	s := start(t, h, "codex")
	h.Limits(t.Context())
	ends := func(what string, want ...float64) {
		t.Helper()
		for e := range h.Send(t.Context(), s, Message{Text: "Go."}) {
			if e.Kind != KindFailed || !e.Failed.Limit.Reached {
				t.Fatalf("%s: %+v", what, e)
			}
			a := of(h, "codex")[0]
			var used []float64
			for _, l := range a.Limits {
				used = append(used, l.Used)
			}
			if !slices.Equal(used, want) || !a.Full || h.RoomFor("codex", "", "") {
				t.Errorf("%s: %+v", what, a)
			}
		}
	}
	figures(100, 63)
	refuse(soon.Format(time.RFC3339), nil)
	ends("new figures", 100, 63)
	figures(58, 63) // the engine has not counted the refusal yet
	ends("late figures", 100, 63)
	if h.Limits(t.Context()); !of(h, "codex")[0].Full {
		t.Error("the same late figures, asked again, make room")
	}
	h.mu.Lock()
	h.known[key{engine: "codex"}].fullAt = time.Now().Add(-lagging - time.Minute)
	h.mu.Unlock()
	if now := h.Limits(t.Context()); len(now) != 2 || now[0].Used != 58 || of(h, "codex")[0].Full || !h.RoomFor("codex", "", "") {
		t.Errorf("later figures do not count: %+v", now)
	}
	refuse(nil, nil)
	ends("a refusal that does not say which limit", 100)
	refuse(nil, object{"code": -32603, "message": "Internal error"})
	ends("no figures", 100)
}
