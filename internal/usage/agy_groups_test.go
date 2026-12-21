package usage

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// `agy -p /usage` as the workstation printed it on 21 November (NO_COLOR=1
// TERM=dumb CI=1).
const agyWorkstationUsage = "Gemini Models\tWeekly Limit Remaining\t96%\t2026-11-28T12:52:41Z\n" +
	"Gemini Models\tFive Hour Limit Remaining\t88%\t2026-11-21T17:52:41Z\n" +
	"Claude and GPT models\tWeekly Limit Remaining\t0%\t2026-11-26T04:32:28Z\n" +
	"Claude and GPT models\tFive Hour Limit Remaining\t100%\t2026-11-21T21:04:27Z\n" +
	"Gemini 4 Argon\tGemini 4 Argon Weekly Limit\t97%\t2026-11-28T09:15:56Z\n"

// Every model `agy models` lists falls in the group it runs on: Argon
// models on the Gemini 4 Argon group, every other Gemini model on Gemini,
// Claude and GPT-OSS on Claude and GPT (spent).
func TestAgyWorkstationGroups(t *testing.T) {
	now, _ := time.Parse(time.RFC3339, "2026-11-21T16:37:00Z")
	q := Quota{Provider: "agy", Known: true, AsOf: now, Windows: parseAgyUsage([]byte(agyWorkstationUsage), now)}
	if len(q.Windows) != 5 {
		t.Fatalf("windows = %+v", q.Windows)
	}
	for model, want := range map[string]struct {
		labels string
		left   int
	}{
		"gemini-4-argon-high":          {"Gemini 4 Argon wk", 97},
		"gemini-4-neon-high":           {"Gemini wk,Gemini 5h", 88},
		"gemini-4-hydrogen-high":       {"Gemini wk,Gemini 5h", 88},
		"gemini-pro-orchestrator-high": {"Gemini wk,Gemini 5h", 88},
		"gemini-3.8-flash-high":        {"Gemini wk,Gemini 5h", 88},
		"claude-opus-5-5-high":         {"Claude and GPT wk,Claude and GPT 5h", 0},
		"claude-sonnet-5-5-high":       {"Claude and GPT wk,Claude and GPT 5h", 0},
		"gpt-oss-120b-medium":          {"Claude and GPT wk,Claude and GPT 5h", 0},
	} {
		wins, ok := q.ModelWindows(model)
		var labels []string
		for _, w := range wins {
			labels = append(labels, w.Label)
		}
		if !ok || strings.Join(labels, ",") != want.labels {
			t.Errorf("%s windows = %v %v; want %s", model, labels, ok, want.labels)
		}
		if w, ok := q.ModelBinding(model); !ok || 100-w.UsedShown() != want.left {
			t.Errorf("%s binding = %+v %v; want %d%% left", model, w, ok, want.left)
		}
	}
	// Without its own group an Argon model runs on Gemini.
	noArgon := Quota{Provider: "agy", Known: true, Windows: q.Windows[:4]}
	if w, ok := noArgon.ModelBinding("gemini-4-argon-high"); !ok || w.Label != "Gemini 5h" {
		t.Fatalf("argon without its group = %+v %v", w, ok)
	}
}

// A signed-out agy prints a sign-in URL instead of figures and waits until
// the bound. agy is not signed in, never at its limit, and the URL with its
// state token is kept nowhere.
func TestAgyAsksForAuthentication(t *testing.T) {
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
	saved, savedUsage := agyModelsLister, agyUsageLister
	t.Cleanup(func() { agyModelsLister, agyUsageLister = saved, savedUsage; resetAgyOffer() })
	resetAgyOffer()
	agyModelsLister = agyListing("gemini-4-argon-high", "claude-opus-5-5-high")
	const prompt = "Authentication required. Please visit the URL https://accounts.example.com/o/oauth2/auth?client_id=x&state=STATE-TOKEN-1234 to sign in.\n"
	agyUsageLister = func(context.Context) ([]byte, error) {
		return []byte(prompt), context.DeadlineExceeded
	}
	now, _ := time.Parse(time.RFC3339, "2026-11-21T16:37:00Z")
	q := readAgy(now, filepath.Join(t.TempDir(), "private", "seen.json"))
	if q.Reason != ReasonNotSignedIn || q.Known || len(q.Windows) != 0 || q.Source() != "not signed in" {
		t.Fatalf("signed-out agy = %+v", q)
	}
	if s := fmt.Sprintf("%#v", q); strings.Contains(s, "STATE-TOKEN") || strings.Contains(s, "https://") {
		t.Fatalf("the sign-in URL is kept: %s", s)
	}
	// The cached answer says the same, still without the URL.
	if q2 := readAgy(now.Add(time.Minute), ""); q2.Reason != ReasonNotSignedIn {
		t.Fatalf("cached = %+v", q2)
	}
}

func TestAgyWindowLabelsAndExpiredRows(t *testing.T) {
	out := "Gemini Models\t5-Hour Limit Remaining\t0.9%\t2026-11-21T16:38:00Z\n" +
		"Gemini Models\tWeekly Limit Remaining\t20%\t2026-11-28T12:52:41Z\n" +
		"Gemini Models\tMonthly Model Budget\t32%\t2026-12-01T00:00:00Z\n" +
		"Gemini Models\tDaily Limit Remaining\t0%\t2026-11-21T16:37:00Z\n" +
		"Gemini Models\tUnknown Limit\tNaN\t2026-12-01T00:00:00Z\n"
	now := time.Date(2026, 11, 21, 16, 37, 0, 0, time.UTC)
	q := Quota{Provider: "agy", Known: true, Windows: parseAgyUsage([]byte(out), now)}
	if len(q.Windows) != 4 || !resetWindow(q.Windows[3], now) || q.Windows[0].Label != "Gemini 5h" || q.Windows[0].LeftShown() != "0.9" ||
		q.Windows[1].Label != "Gemini wk" {
		t.Fatalf("parsed windows = %+v", q.Windows)
	}
	windows, ok := q.ModelWindows("gemini-4-neon-high")
	if !ok || len(windows) != 4 || !resetWindow(windows[3], now) {
		t.Fatalf("model windows = %+v", windows)
	}
	if family, kind := SplitLabel(windows[2].Label); family != "Gemini" || kind != "Monthly Model Budget" {
		t.Fatalf("unfamiliar window label = %q, split as %q / %q", windows[2].Label, family, kind)
	}
}

func TestAgyCachedReadingsBlankExpiredWindows(t *testing.T) {
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
	modelsLister, usageLister := agyModelsLister, agyUsageLister
	t.Cleanup(func() { agyModelsLister, agyUsageLister = modelsLister, usageLister; resetAgyOffer() })
	resetAgyOffer()
	agyModelsLister = agyListing("gemini-4-neon-high")
	now := time.Date(2026, 11, 21, 16, 37, 0, 0, time.UTC)
	short, long := now.Add(30*time.Second), now.Add(time.Minute)
	reads := 0
	agyUsageLister = func(context.Context) ([]byte, error) {
		reads++
		return fmt.Appendf(nil, "Gemini Models\tFive Hour Limit\t0.9%%\t%s\nGemini Models\tWeekly Limit\t64%%\t%s\n",
			short.Format(time.RFC3339), long.Format(time.RFC3339)), nil
	}
	seen := filepath.Join(t.TempDir(), "private", "seen.json")
	if q := ReadAgy(now, seen); !q.Known || len(q.Windows) != 2 {
		t.Fatalf("initial reading = %+v", q)
	}
	wantWeekly := func(q Quota, ok bool) {
		t.Helper()
		if !ok || !q.Known || !q.AsOf.Equal(now) || len(q.Windows) != 2 || !resetWindow(q.Windows[0], short) || q.Windows[1].LeftPercent != 64 || q.Windows[1].Label != "Gemini wk" || !q.Windows[1].Known() {
			t.Fatalf("after the short reset = %+v (ok %v)", q, ok)
		}
	}
	wantWeekly(CachedAgy(short, seen))
	wantWeekly(ReadAgy(short, seen), true)
	if q := ReadAgy(long, seen); !q.Known || len(q.Windows) != 2 || !resetWindow(q.Windows[0], short) || !resetWindow(q.Windows[1], long) || reads != 1 {
		t.Fatalf("after both resets = %+v, %d live reads", q, reads)
	}
	resetAgyOffer()
	wantWeekly(CachedAgy(short, seen))
	if q, ok := CachedAgy(long, seen); !ok || !q.Known || len(q.Windows) != 2 || !resetWindow(q.Windows[0], short) || !resetWindow(q.Windows[1], long) {
		t.Fatalf("persisted quota after both resets = %+v (ok %v)", q, ok)
	}
}

func TestCachedAgyDoesNotWaitDuringCLIRefresh(t *testing.T) {
	resetAgyOffer()
	t.Cleanup(resetAgyOffer)
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	agyUsage.Lock()
	agyUsage.at = at
	agyUsage.windows = []Window{{Label: "Gemini 5h", LeftPercent: 42, ResetsAt: at.Add(time.Hour)}}
	agyUsage.Unlock()

	old := agyUsageLister
	t.Cleanup(func() { agyUsageLister = old })
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	agyUsageLister = func(context.Context) ([]byte, error) {
		close(started)
		<-release
		return nil, nil
	}
	go func() {
		defer close(done)
		_, _, _ = agyUsageWindows(t.Context(), at.Add(AgyQuotaEvery+time.Minute))
	}()
	defer func() {
		close(release)
		<-done
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("agy refresh did not start")
	}

	got := make(chan Quota, 1)
	go func() {
		q, _ := CachedAgy(at.Add(AgyQuotaEvery+time.Minute), "")
		got <- q
	}()
	select {
	case q := <-got:
		if !q.Known || len(q.Windows) != 1 || q.Windows[0].LeftPercent != 42 {
			t.Fatalf("cached agy limits = %+v", q)
		}
	case <-time.After(time.Second):
		t.Fatal("cached agy limits waited for the CLI")
	}
}
