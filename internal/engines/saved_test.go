package engines

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session"
)

// The five windows from a recorded usage report in the earlier Marshal's
// cache format. Move the dates together so the report is still current.
func TestSavedAntigravity(t *testing.T) {
	h, _ := headWith(t, "antigravity", func(f *fake, _ <-chan struct{}) object {
		f.update("usage_update", object{"used": 10615, "size": 1048576})
		return object{"stopReason": "end_turn", "usage": object{"inputTokens": 2479, "outputTokens": 58, "cachedReadTokens": 8078, "thoughtTokens": 55, "totalTokens": 10615}}
	})
	dir, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "marshal")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Minute)
	base := time.Date(2026, 11, 21, 16, 37, 0, 0, time.UTC)
	row := func(label string, left int, reset string) object {
		r, err := time.Parse(time.RFC3339, reset)
		if err != nil {
			t.Fatal(err)
		}
		return object{"Label": label, "LeftPercent": left, "ResetsAt": at.Add(r.Sub(base))}
	}
	rows := []object{
		row("Gemini wk", 96, "2026-11-28T12:52:41Z"),
		row("Gemini 5h", 88, "2026-11-21T17:52:41Z"),
		row("Claude and GPT wk", 0, "2026-11-26T04:32:28Z"),
		row("Claude and GPT 5h", 100, "2026-11-21T21:04:27Z"),
		row("Gemini 4 Argon wk", 97, "2026-11-28T09:15:56Z"),
		row("Gemini 4 Argon 5h", 100, "1970-01-01T00:00:00Z"),
	}
	save := func(when time.Time) {
		data, err := json.Marshal(object{"at": when, "windows": rows})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "agy-usage.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save(at)
	s := start(t, h, "antigravity")
	h.Limits(t.Context())
	account := func() Account { return of(h, "antigravity")[0] }
	a := account()
	gem, _ := a.LimitsFor("gemini-4-neon-high")
	claude, _ := a.LimitsFor("claude-opus-5-5-high")
	argon, _ := a.LimitsFor("gemini-4-argon-high")
	if len(gem) != 2 || gem[0].Used != 4 || gem[1].Used != 12 || gem[1].Window != 5*time.Hour || !gem[1].Asked.Equal(at) ||
		len(claude) != 2 || claude[0].Used != 100 || claude[1].Used != 0 || claude[0].Window != 7*24*time.Hour || claude[0].Resets != rows[2]["ResetsAt"] ||
		len(argon) != 1 || argon[0].Used != 3 || a.Full {
		t.Fatalf("%+v", a)
	}
	if got, why := a.LimitsFor("unknown"); len(got) != 0 || why == "" {
		t.Fatal(got, why)
	}
	save(at.Add(-time.Second))
	if got := h.Limits(t.Context()); len(got) != 0 {
		t.Fatal("adopted an older report", got)
	}
	path := filepath.Join(dir, "agy-usage.json")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := h.Limits(t.Context()); len(got) != 0 || account().NoLimits != "Marshal could not read the saved Antigravity limits." {
		t.Fatal(got, account().NoLimits)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{" {
		t.Fatal("damaged report replaced")
	}
	save(at)
	for range h.Send(t.Context(), s, Message{Text: "Go."}) {
	}
	h.Limits(t.Context())
	if got, why := account().LimitsFor("gemini-pro"); len(got) != 0 || why == "" {
		t.Fatal(got, why)
	}
	save(at.Add(-time.Hour))
	if got := h.Limits(t.Context()); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestSameMaskedAddress(t *testing.T) {
	h := New()
	defer h.Stop()
	who := key{engine: "codex"}
	h.signed(who, true, &session.Account{Email: "first@example.org"})
	h.usedUp(who, session.Limit{Reached: true}, "")
	h.signed(who, true, &session.Account{Email: "first2@example.org"})
	if h.known[who].full {
		t.Fatal("the earlier account's refusal survived")
	}
}
